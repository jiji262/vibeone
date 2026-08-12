package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"
)

const (
	EventUsageUpdated = "usage:updated"
	EventScanProgress = "usage:scan-progress"
	eventIndexUpdated = "usage:index-updated"
	eventIndexRebuilt = "usage:index-rebuilt"
	eventExported     = "usage:exported"
	eventDeleted      = "usage:deleted"
	MaxEventWait      = 25 * time.Second
	defaultEventPoll  = 50 * time.Millisecond
	maxEventBatch     = 256
	maxEventPayload   = 64 << 10
	maxEventBatchBody = 1 << 20
)

type PersistedEvent struct {
	Cursor    int64
	Name      string
	Payload   json.RawMessage
	CreatedAt time.Time
}

type UsageEvent struct {
	Cursor    string          `json:"cursor"`
	Name      string          `json:"name"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"createdAt"`
}

type EventBatch struct {
	Events []UsageEvent `json:"events"`
	Cursor string       `json:"cursor"`
	Reset  bool         `json:"reset,omitempty"`
}

type EventRepository interface {
	ListUsageEvents(context.Context, int64, int) ([]PersistedEvent, error)
}

// EventBoundsRepository reports the retained replay window when event history
// has been compacted. It is optional for compatibility with in-memory callers.
type EventBoundsRepository interface {
	UsageEventBounds(context.Context) (oldest, newest int64, err error)
}

type EventWatcherConfig struct {
	Repository   EventRepository
	PollInterval time.Duration
}

type EventWatcher struct {
	repository EventRepository
	poll       time.Duration
}

func NewEventWatcher(config EventWatcherConfig) (*EventWatcher, error) {
	if config.Repository == nil {
		return nil, fmt.Errorf("usage event repository is required")
	}
	if config.PollInterval < 0 {
		return nil, fmt.Errorf("usage event poll interval is invalid")
	}
	if config.PollInterval == 0 {
		config.PollInterval = defaultEventPoll
	}
	return &EventWatcher{repository: config.Repository, poll: config.PollInterval}, nil
}

func (watcher *EventWatcher) Watch(ctx context.Context, afterCursor string, wait time.Duration) (EventBatch, error) {
	if ctx == nil {
		return EventBatch{}, fmt.Errorf("usage event context is required")
	}
	if err := ctx.Err(); err != nil {
		return EventBatch{}, err
	}
	after, err := parseEventCursor(afterCursor)
	if err != nil {
		return EventBatch{}, err
	}
	if wait < 0 || wait > MaxEventWait {
		return EventBatch{}, fmt.Errorf("usage event wait must be between 0 and %s", MaxEventWait)
	}
	deadline := time.Now().Add(wait)
	for {
		batch, err := watcher.read(ctx, after)
		if err != nil || len(batch.Events) > 0 || wait == 0 {
			return batch, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return batch, nil
		}
		if err := waitForPoll(ctx, minDuration(watcher.poll, remaining)); err != nil {
			return EventBatch{}, err
		}
	}
}

func (watcher *EventWatcher) read(ctx context.Context, after int64) (EventBatch, error) {
	if bounds, ok := watcher.repository.(EventBoundsRepository); ok {
		oldest, newest, err := bounds.UsageEventBounds(ctx)
		if err != nil {
			return EventBatch{}, fmt.Errorf("read usage event bounds: %w", err)
		}
		if newest < after {
			return eventJournalGap(after, newest, true), nil
		}
		if oldest > 0 && after < oldest-1 {
			return eventJournalGap(after, newest, false), nil
		}
	}
	items, err := watcher.repository.ListUsageEvents(ctx, after, maxEventBatch)
	if err != nil {
		return EventBatch{}, fmt.Errorf("read usage events: %w", err)
	}
	items = append([]PersistedEvent(nil), items...)
	if err := validateEventBatchBounds(items); err != nil {
		return EventBatch{}, err
	}
	sort.Slice(items, func(left, right int) bool { return items[left].Cursor < items[right].Cursor })
	if len(items) > 0 && items[0].Cursor > after+1 {
		newest := items[len(items)-1].Cursor
		if bounds, ok := watcher.repository.(EventBoundsRepository); ok {
			_, latest, err := bounds.UsageEventBounds(ctx)
			if err != nil {
				return EventBatch{}, fmt.Errorf("refresh usage event bounds: %w", err)
			}
			newest = latest
		}
		return eventJournalGap(after, newest, false), nil
	}
	batch := EventBatch{Events: make([]UsageEvent, 0, len(items)), Cursor: strconv.FormatInt(after, 10)}
	last := after
	totalPayload := 0
	for _, item := range items {
		if item.Cursor <= last {
			return EventBatch{}, fmt.Errorf("usage event cursors are not strictly increasing")
		}
		oversized := len(item.Payload) > maxEventPayload || totalPayload > maxEventBatchBody-len(item.Payload)
		totalPayload += len(item.Payload)
		event, err := sanitizePersistedEvent(item)
		if oversized || err != nil {
			event = invalidUsageEvent(item)
		}
		last = item.Cursor
		event.Cursor = strconv.FormatInt(item.Cursor, 10)
		batch.Events = append(batch.Events, event)
	}
	batch.Cursor = strconv.FormatInt(last, 10)
	return batch, nil
}

func invalidUsageEvent(item PersistedEvent) UsageEvent {
	return UsageEvent{
		Name: EventUsageUpdated, Payload: json.RawMessage(`{"reason":"event_journal_invalidated"}`),
		CreatedAt: item.CreatedAt.UTC(),
	}
}

func eventJournalGap(after, newest int64, reset bool) EventBatch {
	cursor := strconv.FormatInt(after, 10)
	if reset {
		cursor = "0"
	}
	if newest == 0 || (!reset && newest <= after) {
		return EventBatch{Events: []UsageEvent{}, Cursor: cursor, Reset: reset}
	}
	reason := "event_journal_gap"
	if reset {
		reason = "event_journal_reset"
	}
	gap := UsageEvent{
		Cursor: strconv.FormatInt(newest, 10), Name: EventUsageUpdated,
		Payload: json.RawMessage(fmt.Sprintf(`{"reason":"%s"}`, reason)), CreatedAt: time.Now().UTC(),
	}
	return EventBatch{Events: []UsageEvent{gap}, Cursor: gap.Cursor, Reset: reset}
}

func validateEventBatchBounds(items []PersistedEvent) error {
	if len(items) > maxEventBatch {
		return fmt.Errorf("usage event batch exceeds item limit")
	}
	return nil
}

func parseEventCursor(value string) (int64, error) {
	if value == "" {
		value = "0"
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 || strconv.FormatInt(parsed, 10) != value {
		return 0, fmt.Errorf("usage event cursor is invalid")
	}
	return parsed, nil
}

func waitForPoll(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func minDuration(left, right time.Duration) time.Duration {
	if left < right {
		return left
	}
	return right
}

func (server *Server) eventsHandler(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeRPCError(writer, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if !server.authorized(request) {
		writeRPCError(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	if server.watcher == nil {
		writeRPCError(writer, http.StatusServiceUnavailable, "events_unavailable")
		return
	}
	after, wait, err := decodeEventQuery(request)
	if err != nil {
		writeRPCError(writer, http.StatusBadRequest, "invalid_request")
		return
	}
	batch, err := server.watcher.Watch(request.Context(), after, wait)
	if err != nil {
		writeRPCError(writer, http.StatusUnprocessableEntity, "operation_failed")
		return
	}
	server.lastEventHeartbeat.Store(server.now().UTC().UnixNano())
	writeJSON(writer, http.StatusOK, map[string]any{"result": batch})
}

func decodeEventQuery(request *http.Request) (string, time.Duration, error) {
	query := request.URL.Query()
	for key, values := range query {
		if (key != "afterCursor" && key != "waitMillis") || len(values) != 1 {
			return "", 0, fmt.Errorf("invalid event query")
		}
	}
	after := query.Get("afterCursor")
	if after == "" {
		after = "0"
	}
	waitMillis := int64(MaxEventWait / time.Millisecond)
	if value := query.Get("waitMillis"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil || parsed < 0 || parsed > int64(MaxEventWait/time.Millisecond) {
			return "", 0, fmt.Errorf("invalid event wait")
		}
		waitMillis = parsed
	}
	wait := time.Duration(waitMillis) * time.Millisecond
	if _, err := parseEventCursor(after); err != nil || wait > MaxEventWait {
		return "", 0, fmt.Errorf("invalid event query")
	}
	return after, wait, nil
}
