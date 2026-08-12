package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/agent"
)

const (
	bridgeCursorMaxBytes   = 128
	defaultEventRetryDelay = 250 * time.Millisecond
	bridgeEventWatchSlack  = 5 * time.Second
)

type eventPumpOptions struct {
	loadCursor  func() (string, error)
	storeCursor func(string) error
	retryDelay  time.Duration
	wait        time.Duration
}

func applyEventPumpDefaults(options eventPumpOptions) eventPumpOptions {
	if options.loadCursor == nil {
		options.loadCursor = loadBridgeCursor
	}
	if options.storeCursor == nil {
		options.storeCursor = storeBridgeCursor
	}
	options.retryDelay = boundedDuration(options.retryDelay, defaultEventRetryDelay, time.Second)
	options.wait = boundedDuration(options.wait, agent.MaxEventWait, agent.MaxEventWait)
	return options
}

func (service *UsageService) pumpUsageEvents() {
	cursor, err := service.loadUsageEventCursor()
	for err == nil && service.parent.Err() == nil {
		batch, watchErr := service.watchUsageEvents(cursor)
		if watchErr != nil {
			if !service.retryUsageEvents() {
				return
			}
			continue
		}
		cursor, err = service.deliverUsageEventBatch(cursor, batch)
		if err != nil {
			if !service.retryUsageEvents() {
				return
			}
			err = nil
		}
	}
}

func (service *UsageService) watchUsageEvents(cursor string) (agent.EventBatch, error) {
	ctx, cancel := context.WithTimeout(service.parent, service.events.wait+bridgeEventWatchSlack)
	defer cancel()
	return service.client.WatchUsageEvents(ctx, cursor, service.events.wait)
}

func (service *UsageService) loadUsageEventCursor() (string, error) {
	for {
		cursor, err := service.events.loadCursor()
		if err == nil || !service.retryUsageEvents() {
			return cursor, err
		}
	}
}

func (service *UsageService) retryUsageEvents() bool {
	timer := time.NewTimer(service.events.retryDelay)
	defer timer.Stop()
	select {
	case <-service.parent.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (service *UsageService) deliverUsageEventBatch(cursor string, batch agent.EventBatch) (string, error) {
	current, err := parseBridgeCursor(cursor)
	if err != nil {
		return cursor, err
	}
	if batch.Reset {
		if err := service.events.storeCursor("0"); err != nil {
			return cursor, err
		}
		cursor, current = "0", 0
	}
	for _, event := range batch.Events {
		next, err := parseBridgeCursor(event.Cursor)
		if err != nil || next <= current {
			return cursor, fmt.Errorf("usage event cursor is not increasing")
		}
		payload, forward, err := bridgeEventPayload(event)
		if err != nil {
			if !consumeUnrecognizedUsageEvent(event.Name) {
				return cursor, err
			}
			if err := service.events.storeCursor(event.Cursor); err != nil {
				return cursor, err
			}
			cursor, current = event.Cursor, next
			continue
		}
		if forward {
			if err := service.emitUsageEvent(event.Name, payload); err != nil {
				return cursor, err
			}
		}
		if err := service.events.storeCursor(event.Cursor); err != nil {
			return cursor, err
		}
		cursor, current = event.Cursor, next
	}
	if batch.Cursor != cursor {
		return cursor, fmt.Errorf("usage event batch cursor mismatch")
	}
	return cursor, nil
}

func (service *UsageService) emitUsageEvent(name string, payload any) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("emit usage event")
		}
	}()
	_ = service.emitter.Emit(name, payload)
	return nil
}

func bridgeEventPayload(event agent.UsageEvent) (any, bool, error) {
	switch event.Name {
	case agent.EventUsageUpdated:
		var payload UsageUpdatedPayload
		if err := decodeBridgeEvent(event.Payload, &payload); err != nil {
			return nil, false, err
		}
		if negativeUsagePayload(payload) {
			return nil, false, fmt.Errorf("usage updated event has negative counts")
		}
		payload.EventCursor = event.Cursor
		return payload, true, nil
	case agent.EventScanProgress:
		payload, err := bridgeScanEvent(event)
		return payload, err == nil, err
	case "usage:index-updated", "usage:index-rebuilt", "usage:exported", "usage:deleted":
		if err := validateInternalUsageEvent(event); err != nil {
			return nil, false, err
		}
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("usage event name is not allowlisted")
	}
}

func consumeUnrecognizedUsageEvent(name string) bool {
	return name != agent.EventUsageUpdated && name != agent.EventScanProgress
}

func validateInternalUsageEvent(event agent.UsageEvent) error {
	switch event.Name {
	case "usage:index-updated", "usage:index-rebuilt":
		var payload struct {
			Documents int `json:"documents"`
		}
		if err := decodeBridgeEvent(event.Payload, &payload); err != nil || payload.Documents < 0 {
			return fmt.Errorf("usage internal event is invalid")
		}
	case "usage:exported":
		var payload struct {
			ArtifactID string `json:"artifactId"`
		}
		if err := decodeBridgeEvent(event.Payload, &payload); err != nil || payload.ArtifactID == "" {
			return fmt.Errorf("usage internal event is invalid")
		}
	case "usage:deleted":
		var payload struct {
			SessionsDeleted int64     `json:"sessionsDeleted"`
			RequestsDeleted int64     `json:"requestsDeleted"`
			DeletedAt       time.Time `json:"deletedAt"`
		}
		if err := decodeBridgeEvent(event.Payload, &payload); err != nil ||
			payload.SessionsDeleted < 0 || payload.RequestsDeleted < 0 || payload.DeletedAt.IsZero() {
			return fmt.Errorf("usage internal event is invalid")
		}
	}
	return nil
}

func bridgeScanEvent(event agent.UsageEvent) (UsageScanProgressPayload, error) {
	var wire struct {
		SourceID                                    string              `json:"sourceId"`
		Status                                      usage.CollectStatus `json:"status"`
		Discovered, Imported, Deduplicated, Skipped int
	}
	if err := decodeBridgeEvent(event.Payload, &wire); err != nil {
		return UsageScanProgressPayload{}, err
	}
	values := []int{wire.Discovered, wire.Imported, wire.Deduplicated, wire.Skipped}
	if !validBridgeEventSource(wire.SourceID) || !validBridgeCollectStatus(wire.Status) || hasNegative(values) {
		return UsageScanProgressPayload{}, fmt.Errorf("usage scan event is invalid")
	}
	completed, ok := addBridgeCounts(wire.Imported, wire.Deduplicated, wire.Skipped)
	if !ok {
		return UsageScanProgressPayload{}, fmt.Errorf("usage scan event count overflows")
	}
	return UsageScanProgressPayload{
		SourceID: wire.SourceID, Status: wire.Status, Phase: string(wire.Status),
		Discovered: wire.Discovered, Imported: wire.Imported, Deduplicated: wire.Deduplicated,
		Skipped: wire.Skipped, Completed: completed, Total: wire.Discovered, EventCursor: event.Cursor,
	}, nil
}

func validBridgeEventSource(value string) bool {
	return value == usage.SourceClaude || value == usage.SourceCodex ||
		value == usage.SourceRelay || value == "cursorhub-legacy"
}

func validBridgeCollectStatus(value usage.CollectStatus) bool {
	return value == usage.CollectStatusComplete || value == usage.CollectStatusPartial ||
		value == usage.CollectStatusSkipped || value == usage.CollectStatusFailed
}

func addBridgeCounts(values ...int) (int, bool) {
	total, maximum := 0, int(^uint(0)>>1)
	for _, value := range values {
		if value < 0 || value > maximum-total {
			return 0, false
		}
		total += value
	}
	return total, true
}

func hasNegative(values []int) bool {
	for _, value := range values {
		if value < 0 {
			return true
		}
	}
	return false
}

func decodeBridgeEvent(data []byte, destination any) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("decode usage event payload: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("usage event payload has trailing JSON")
	}
	return nil
}

func loadBridgeCursor() (string, error) {
	if err := appdata.EnsureAssistantHome(); err != nil {
		return "", err
	}
	file, err := appdata.SecureOpenFile(bridgeCursorRelativePath(), os.O_RDONLY, appdata.UsageFileMode())
	if os.IsNotExist(err) {
		return "0", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, bridgeCursorMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("read usage bridge cursor")
	}
	if len(data) > bridgeCursorMaxBytes {
		return "0", nil
	}
	cursor, err := decodeBridgeCursor(data)
	if err != nil {
		return "0", nil
	}
	return cursor, nil
}

func decodeBridgeCursor(data []byte) (string, error) {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') || !decoder.More() {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	key, err := decoder.Token()
	if err != nil || key != "cursor" {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	var cursor string
	if err := decoder.Decode(&cursor); err != nil || decoder.More() {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	_, err = parseBridgeCursor(cursor)
	return cursor, err
}

func storeBridgeCursor(cursor string) error {
	if _, err := parseBridgeCursor(cursor); err != nil {
		return err
	}
	if err := appdata.EnsureAssistantHome(); err != nil {
		return err
	}
	file, temporary, err := appdata.SecureCreateTemp(bridgeCursorTempDir(), "bridge-cursor")
	if err != nil {
		return err
	}
	remove := true
	defer func() {
		_ = file.Close()
		if remove {
			_ = appdata.SecureRemove(temporary)
		}
	}()
	data, _ := json.Marshal(struct {
		Cursor string `json:"cursor"`
	}{Cursor: cursor})
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := appdata.FinalizeUsageAtomic(temporary, bridgeCursorRelativePath()); err != nil {
		return err
	}
	remove = false
	return nil
}
