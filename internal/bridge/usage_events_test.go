package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/agent"
)

type emittedUsageEvent struct {
	name    string
	payload any
}

type emitterStub struct {
	events chan emittedUsageEvent
}

func (stub *emitterStub) Emit(name string, data ...any) bool {
	var payload any
	if len(data) == 1 {
		payload = data[0]
	}
	stub.events <- emittedUsageEvent{name: name, payload: payload}
	return false
}

func TestUsageEventPumpEmitsAllowlistedPayloadAndResumesCursor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	firstWatch := make(chan string, 1)
	client := &bridgeClientStub{watch: func(ctx context.Context, after string, _ time.Duration) (agent.EventBatch, error) {
		select {
		case firstWatch <- after:
		default:
		}
		if after == "0" {
			return agent.EventBatch{Cursor: "2", Events: []agent.UsageEvent{
				{Cursor: "1", Name: agent.EventUsageUpdated, Payload: json.RawMessage(`{"requests":2}`)},
				{Cursor: "2", Name: agent.EventScanProgress, Payload: json.RawMessage(`{"sourceId":"codex","status":"complete","imported":1}`)},
			}}, nil
		}
		<-ctx.Done()
		return agent.EventBatch{}, ctx.Err()
	}}
	emitter := &emitterStub{events: make(chan emittedUsageEvent, 4)}
	newBridgeForTest(t, client, &agentControlStub{}, UsageServiceConfig{Context: ctx, Emitter: emitter})
	if after := <-firstWatch; after != "0" {
		t.Fatalf("initial cursor = %q", after)
	}
	requireEmittedUsageEvents(t, emitter, []string{agent.EventUsageUpdated, agent.EventScanProgress})
	waitForCursor(t, "2")
	cancel()

	resumed := make(chan string, 1)
	ctx2, cancel2 := context.WithCancel(context.Background())
	client2 := &bridgeClientStub{watch: func(ctx context.Context, after string, _ time.Duration) (agent.EventBatch, error) {
		resumed <- after
		<-ctx.Done()
		return agent.EventBatch{}, ctx.Err()
	}}
	newBridgeForTest(t, client2, &agentControlStub{}, UsageServiceConfig{Context: ctx2, Emitter: emitter})
	if after := <-resumed; after != "2" {
		t.Fatalf("resumed cursor = %q, want 2", after)
	}
	cancel2()
}

func requireEmittedUsageEvents(t *testing.T, emitter *emitterStub, names []string) {
	t.Helper()
	for index, want := range names {
		select {
		case event := <-emitter.events:
			encoded, _ := json.Marshal(event.payload)
			if event.name != want || !json.Valid(encoded) || containsRawField(encoded) {
				t.Fatalf("event %d = %s %s", index, event.name, encoded)
			}
			if !jsonContainsCursor(encoded, index+1) {
				t.Fatalf("event %d lacks eventCursor: %s", index, encoded)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for event %d", index)
		}
	}
}

func TestUsageEventPumpReplaysWhenCursorPersistenceFailsAfterEmit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	afters := make([]string, 0, 2)
	client := &bridgeClientStub{watch: func(_ context.Context, after string, _ time.Duration) (agent.EventBatch, error) {
		mu.Lock()
		afters = append(afters, after)
		mu.Unlock()
		return agent.EventBatch{Cursor: "1", Events: []agent.UsageEvent{{
			Cursor: "1", Name: agent.EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`),
		}}}, nil
	}}
	emitter := &emitterStub{events: make(chan emittedUsageEvent, 4)}
	storeCalls := 0
	config := UsageServiceConfig{Client: client, AgentControl: &agentControlStub{}, Emitter: emitter, Context: ctx}
	service, err := newUsageService(config, eventPumpOptions{
		loadCursor: func() (string, error) { return "0", nil },
		storeCursor: func(string) error {
			storeCalls++
			if storeCalls == 1 {
				return errors.New("simulated crash window")
			}
			cancel()
			return nil
		},
		retryDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = service
	for index := 0; index < 2; index++ {
		select {
		case <-emitter.events:
		case <-time.After(time.Second):
			t.Fatal("event was not replayed")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(afters) < 2 || afters[0] != "0" || afters[1] != "0" {
		t.Fatalf("watch cursors = %v, want replay from 0", afters)
	}
}

func TestUsageEventPayloadRejectsUnknownAndRawFields(t *testing.T) {
	for _, event := range []agent.UsageEvent{
		{Cursor: "1", Name: "usage:raw", Payload: json.RawMessage(`{}`)},
		{Cursor: "1", Name: agent.EventUsageUpdated, Payload: json.RawMessage(`{"raw":"secret"}`)},
		{Cursor: "1", Name: agent.EventScanProgress, Payload: json.RawMessage(`{"sourceId":"__proto__","status":"complete"}`)},
	} {
		if _, _, err := bridgeEventPayload(event); err == nil {
			t.Fatalf("unsafe event was accepted: %#v", event)
		}
	}
}

func TestUsageEventPumpConsumesInternalJournalEventsAndResumesAfterRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	emitter := &emitterStub{events: make(chan emittedUsageEvent, 2)}
	stored := "0"
	service, err := newUsageService(UsageServiceConfig{
		Client: &bridgeClientStub{}, AgentControl: &agentControlStub{}, Context: ctx,
	}, eventPumpOptions{
		loadCursor:  func() (string, error) { return stored, nil },
		storeCursor: func(cursor string) error { stored = cursor; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	service.emitter = emitter
	batch := agent.EventBatch{Cursor: "5", Events: []agent.UsageEvent{
		{Cursor: "1", Name: "usage:index-updated", Payload: json.RawMessage(`{"documents":1}`)},
		{Cursor: "2", Name: "usage:index-rebuilt", Payload: json.RawMessage(`{"documents":2}`)},
		{Cursor: "3", Name: "usage:exported", Payload: json.RawMessage(`{"artifactId":"sha256:private"}`)},
		{Cursor: "4", Name: "usage:deleted", Payload: json.RawMessage(`{"sessionsDeleted":1,"requestsDeleted":1,"deletedAt":"2026-08-11T00:00:00Z"}`)},
		{Cursor: "5", Name: agent.EventUsageUpdated, Payload: json.RawMessage(`{"sessions":1}`)},
	}}
	cursor, err := service.deliverUsageEventBatch("0", batch)
	if err != nil || cursor != "5" || stored != "5" {
		t.Fatalf("delivery cursor=%q stored=%q err=%v", cursor, stored, err)
	}
	requireForwardedUsageUpdate(t, emitter, 5)
	requireNoUsageEvent(t, emitter)
	if cursor, err = service.loadUsageEventCursor(); err != nil || cursor != "5" {
		t.Fatalf("restart cursor = %q err=%v", cursor, err)
	}
}

func requireForwardedUsageUpdate(t *testing.T, emitter *emitterStub, cursor int) {
	t.Helper()
	select {
	case event := <-emitter.events:
		if event.name != agent.EventUsageUpdated || !jsonContainsCursor(mustJSON(t, event.payload), cursor) {
			t.Fatalf("forwarded event = %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("updated event was not forwarded")
	}
}

func requireNoUsageEvent(t *testing.T, emitter *emitterStub) {
	t.Helper()
	select {
	case event := <-emitter.events:
		t.Fatalf("internal event was forwarded: %#v", event)
	default:
	}
}

func TestUsageEventPumpResetsPersistedCursorAfterJournalRecreation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stored := make([]string, 0, 2)
	service, err := newUsageService(UsageServiceConfig{
		Client: &bridgeClientStub{}, AgentControl: &agentControlStub{}, Emitter: &emitterStub{events: make(chan emittedUsageEvent, 1)}, Context: ctx,
	}, eventPumpOptions{
		loadCursor:  func() (string, error) { return "500", nil },
		storeCursor: func(cursor string) error { stored = append(stored, cursor); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	batch := agent.EventBatch{Reset: true, Cursor: "2", Events: []agent.UsageEvent{{
		Cursor: "2", Name: agent.EventUsageUpdated, Payload: json.RawMessage(`{"reason":"event_journal_reset"}`),
	}}}
	cursor, err := service.deliverUsageEventBatch("500", batch)
	if err != nil || cursor != "2" || len(stored) != 2 || stored[0] != "0" || stored[1] != "2" {
		t.Fatalf("reset delivery cursor=%q stored=%v err=%v", cursor, stored, err)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestUsageBridgeCursorRejectsNonCanonicalAndRecoversCorruption(t *testing.T) {
	for _, data := range []string{`{"cursor":"01"}`, `{"cursor":"1","cursor":"2"}`, `{"cursor":"1","extra":true}`} {
		if _, err := decodeBridgeCursor([]byte(data)); err == nil {
			t.Fatalf("invalid cursor was accepted: %s", data)
		}
	}
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	file, err := appdata.SecureOpenFile(bridgeCursorRelativePath(), os.O_CREATE|os.O_WRONLY, appdata.UsageFileMode())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString(`{"cursor":"broken"}`)
	_ = file.Close()
	if cursor, err := loadBridgeCursor(); err != nil || cursor != "0" {
		t.Fatalf("corrupt cursor recovery = %q, %v", cursor, err)
	}
}

func TestUsageEventWatchUsesBridgeOwnedDeadline(t *testing.T) {
	client := &bridgeClientStub{watch: func(ctx context.Context, _ string, _ time.Duration) (agent.EventBatch, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > bridgeEventWatchSlack+time.Second {
			t.Fatalf("watch deadline = %v, ok=%v", deadline, ok)
		}
		return agent.EventBatch{Cursor: "0"}, nil
	}}
	config := UsageServiceConfig{Client: client, AgentControl: &agentControlStub{}}
	service, err := newUsageService(config, eventPumpOptions{wait: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.watchUsageEvents("0"); err != nil {
		t.Fatal(err)
	}
}

func jsonContainsCursor(data []byte, cursor int) bool {
	var value map[string]any
	if json.Unmarshal(data, &value) != nil {
		return false
	}
	return value["eventCursor"] == strconv.Itoa(cursor)
}

func containsRawField(data []byte) bool { return bytes.Contains(bytes.ToLower(data), []byte(`"raw`)) }

func waitForCursor(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		cursor, err := loadBridgeCursor()
		if err == nil && cursor == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("bridge cursor did not reach %s", want)
}
