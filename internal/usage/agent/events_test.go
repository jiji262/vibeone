package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type eventRepositoryStub struct {
	events      []PersistedEvent
	calls       int
	ignoreLimit bool
	onBounds    func()
}

func (stub *eventRepositoryStub) UsageEventBounds(_ context.Context) (int64, int64, error) {
	if len(stub.events) == 0 {
		return 0, 0, nil
	}
	oldest, newest := stub.events[0].Cursor, stub.events[0].Cursor
	for _, event := range stub.events[1:] {
		if event.Cursor < oldest {
			oldest = event.Cursor
		}
		if event.Cursor > newest {
			newest = event.Cursor
		}
	}
	onBounds := stub.onBounds
	stub.onBounds = nil
	if onBounds != nil {
		onBounds()
	}
	return oldest, newest, nil
}

func TestEventEndpointResumesWithoutRawPayload(t *testing.T) {
	token := strings.Repeat("f", 43)
	repository := &eventRepositoryStub{events: []PersistedEvent{
		{Cursor: 8, Name: EventScanProgress, Payload: json.RawMessage(`{"sourceId":"codex","status":"complete","discovered":1,"imported":1,"deduplicated":0,"skipped":0}`)},
		{Cursor: 9, Name: EventUsageUpdated, Payload: json.RawMessage(`{"requests":2}`)},
	}}
	server, err := NewServer(ServerConfig{Service: &serviceStub{}, Events: repository, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, eventsPath+"?afterCursor=7&waitMillis=0", nil)
	request.Header.Set(authorizationHeader, "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || bytes.Contains(response.Body.Bytes(), []byte("raw")) {
		t.Fatalf("event response = %d %s", response.Code, response.Body.String())
	}
	var envelope struct {
		Result EventBatch `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Result.Cursor != "9" || len(envelope.Result.Events) != 2 {
		t.Fatalf("event result = %#v", envelope.Result)
	}
}

func (stub *eventRepositoryStub) ListUsageEvents(_ context.Context, after int64, limit int) ([]PersistedEvent, error) {
	stub.calls++
	result := make([]PersistedEvent, 0, limit)
	for _, event := range stub.events {
		if event.Cursor > after && (stub.ignoreLimit || len(result) < limit) {
			result = append(result, event)
		}
	}
	return result, nil
}

func TestEventWatcherEnforcesRepositoryOutputBounds(t *testing.T) {
	items := make([]PersistedEvent, maxEventBatch+1)
	for index := range items {
		items[index] = PersistedEvent{Cursor: int64(index + 1), Name: EventUsageUpdated, Payload: json.RawMessage(`{}`)}
	}
	watcher, err := NewEventWatcher(EventWatcherConfig{Repository: &eventRepositoryStub{events: items, ignoreLimit: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watcher.Watch(context.Background(), "0", 0); err == nil {
		t.Fatal("oversized repository event batch was accepted")
	}
	huge := bytes.Repeat([]byte("x"), maxEventPayload+1)
	payload := append(append([]byte(`{"value":"`), huge...), []byte(`"}`)...)
	watcher, _ = NewEventWatcher(EventWatcherConfig{Repository: &eventRepositoryStub{events: []PersistedEvent{{Cursor: 1, Name: EventUsageUpdated, Payload: payload}}}})
	batch, err := watcher.Watch(context.Background(), "0", 0)
	if err != nil || len(batch.Events) != 1 || !bytes.Contains(batch.Events[0].Payload, []byte(`"event_journal_invalidated"`)) {
		t.Fatalf("oversized repository recovery = %#v err=%v", batch, err)
	}
}

func TestEventWatcherOrdersAndResumesDecimalCursors(t *testing.T) {
	repository := &eventRepositoryStub{events: []PersistedEvent{
		{Cursor: 9, Name: EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)},
		{Cursor: 8, Name: EventScanProgress, Payload: json.RawMessage(`{"sourceId":"codex","status":"complete","discovered":1,"imported":1,"deduplicated":0,"skipped":0}`)},
	}}
	watcher, err := NewEventWatcher(EventWatcherConfig{Repository: repository, PollInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	batch, err := watcher.Watch(context.Background(), "7", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Events) != 2 || batch.Events[0].Cursor != "8" || batch.Events[1].Cursor != "9" || batch.Cursor != "9" {
		t.Fatalf("unexpected resumed batch: %#v", batch)
	}
}

func TestEventWatcherInvalidatesCursorBehindRetainedJournalAndResumesCurrent(t *testing.T) {
	repository := &eventRepositoryStub{events: []PersistedEvent{
		{Cursor: 10, Name: EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)},
		{Cursor: 11, Name: EventScanProgress, Payload: json.RawMessage(`{"sourceId":"codex","status":"complete","discovered":1,"imported":1,"deduplicated":0,"skipped":0}`)},
	}}
	watcher, err := NewEventWatcher(EventWatcherConfig{Repository: repository})
	if err != nil {
		t.Fatal(err)
	}
	batch, err := watcher.Watch(context.Background(), "3", 0)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Cursor != "11" || batch.Reset || len(batch.Events) != 1 || batch.Events[0].Name != EventUsageUpdated ||
		!bytes.Contains(batch.Events[0].Payload, []byte(`"event_journal_gap"`)) {
		t.Fatalf("gap batch = %#v", batch)
	}
	repository.events = append(repository.events, PersistedEvent{Cursor: 12, Name: EventUsageUpdated, Payload: json.RawMessage(`{"requests":1}`)})
	resumed, err := watcher.Watch(context.Background(), batch.Cursor, 0)
	if err != nil || resumed.Cursor != "12" || len(resumed.Events) != 1 || resumed.Events[0].Cursor != "12" {
		t.Fatalf("resumed batch = %#v err=%v", resumed, err)
	}
}

func TestEventWatcherInvalidatesWhenRetentionChangesBetweenBoundsAndRead(t *testing.T) {
	repository := &eventRepositoryStub{events: []PersistedEvent{{Cursor: 100, Name: EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)}}}
	for cursor := int64(101); cursor <= 129; cursor++ {
		repository.events = append(repository.events, PersistedEvent{Cursor: cursor, Name: EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)})
	}
	repository.onBounds = func() {
		repository.events = repository.events[:0]
		for cursor := int64(130); cursor <= 140; cursor++ {
			repository.events = append(repository.events, PersistedEvent{Cursor: cursor, Name: EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)})
		}
	}
	watcher, _ := NewEventWatcher(EventWatcherConfig{Repository: repository})
	batch, err := watcher.Watch(context.Background(), "100", 0)
	if err != nil || batch.Cursor != "140" || batch.Reset || len(batch.Events) != 1 ||
		!bytes.Contains(batch.Events[0].Payload, []byte(`"event_journal_gap"`)) {
		t.Fatalf("retention race batch = %#v err=%v", batch, err)
	}
}

func TestEventWatcherResetsAfterJournalRecreation(t *testing.T) {
	repository := &eventRepositoryStub{events: []PersistedEvent{
		{Cursor: 1, Name: EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)},
		{Cursor: 2, Name: EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)},
	}}
	watcher, _ := NewEventWatcher(EventWatcherConfig{Repository: repository})
	batch, err := watcher.Watch(context.Background(), "500", 0)
	if err != nil || !batch.Reset || batch.Cursor != "2" || len(batch.Events) != 1 ||
		!bytes.Contains(batch.Events[0].Payload, []byte(`"event_journal_reset"`)) {
		t.Fatalf("reset batch = %#v err=%v", batch, err)
	}
}

func TestEventWatcherRejectsRawPayloadAndExcessWait(t *testing.T) {
	repository := &eventRepositoryStub{events: []PersistedEvent{{
		Cursor: 1, Name: EventUsageUpdated, Payload: json.RawMessage(`{"rawBody":"secret"}`),
	}}}
	watcher, err := NewEventWatcher(EventWatcherConfig{Repository: repository})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watcher.Watch(context.Background(), "0", MaxEventWait+time.Millisecond); err == nil {
		t.Fatal("excessive event wait was accepted")
	}
	for _, payload := range []json.RawMessage{
		json.RawMessage(`{"rawBody":"secret"}`), json.RawMessage(`{"message":"Bearer secret"}`), json.RawMessage(`{"Sessions":1}`),
	} {
		repository.events[0].Payload = payload
		batch, err := watcher.Watch(context.Background(), "0", 0)
		if err != nil || len(batch.Events) != 1 || bytes.Contains(batch.Events[0].Payload, []byte("secret")) ||
			!bytes.Contains(batch.Events[0].Payload, []byte(`"event_journal_invalidated"`)) {
			t.Fatalf("unsafe payload recovery = %#v err=%v", batch, err)
		}
	}
}

func TestEventWatcherMapsInternalJournalEventsWithoutBreakingCursor(t *testing.T) {
	repository := &eventRepositoryStub{events: []PersistedEvent{
		{Cursor: 10, Name: eventIndexUpdated, Payload: json.RawMessage(`{"documents":3}`)},
		{Cursor: 11, Name: eventDeleted, Payload: json.RawMessage(`{"sessionsDeleted":1}`)},
		{Cursor: 12, Name: EventScanProgress, Payload: json.RawMessage(`{"sourceId":"codex","status":"complete","discovered":1,"imported":1,"deduplicated":0,"skipped":0}`)},
		{Cursor: 13, Name: eventExported, Payload: json.RawMessage(`{"artifactId":"sha256:private"}`)},
	}}
	watcher, err := NewEventWatcher(EventWatcherConfig{Repository: repository})
	if err != nil {
		t.Fatal(err)
	}
	batch, err := watcher.Watch(context.Background(), "9", 0)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Cursor != "13" || len(batch.Events) != 4 {
		t.Fatalf("internal journal batch = %#v", batch)
	}
	if batch.Events[0].Name != EventUsageUpdated || batch.Events[1].Name != EventUsageUpdated || batch.Events[2].Name != EventScanProgress || batch.Events[3].Name != EventUsageUpdated {
		t.Fatalf("mixed journal events were not normalized: %#v", batch.Events)
	}
	if bytes.Contains(batch.Events[3].Payload, []byte("sha256:private")) {
		t.Fatal("export artifact identity leaked through invalidation payload")
	}
	repository.events = append(repository.events, PersistedEvent{Cursor: 14, Name: EventUsageUpdated, Payload: json.RawMessage(`{"requests":1}`)})
	resumed, err := watcher.Watch(context.Background(), batch.Cursor, 0)
	if err != nil || resumed.Cursor != "14" || len(resumed.Events) != 1 {
		t.Fatalf("resume after mixed batch = %#v err=%v", resumed, err)
	}
}
