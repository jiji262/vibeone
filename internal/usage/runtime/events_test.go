package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage/store"
)

func TestEventRepositoryMapsOrderedDetachedJournalEvents(t *testing.T) {
	local := time.FixedZone("UTC+8", 8*60*60)
	backend := &eventStoreStub{events: []store.JournalEvent{
		{Cursor: 9, Name: "usage:deleted", Payload: json.RawMessage(`{"requestsDeleted":1}`), CreatedAt: time.Date(2026, 8, 10, 8, 0, 0, 0, local)},
		{Cursor: 8, Name: "usage:updated", Payload: json.RawMessage(`{"requests":1}`), CreatedAt: time.Date(2026, 8, 10, 7, 0, 0, 0, local)},
	}}
	repository, err := NewEventRepository(backend)
	if err != nil {
		t.Fatal(err)
	}
	events, err := repository.ListUsageEvents(context.Background(), 7, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Cursor != 8 || events[1].Cursor != 9 {
		t.Fatalf("events = %#v", events)
	}
	if events[0].CreatedAt.Location() != time.UTC {
		t.Fatalf("createdAt location = %v", events[0].CreatedAt.Location())
	}
	events[0].Payload[0] = '['
	if backend.events[1].Payload[0] != '{' {
		t.Fatal("mapped payload aliases store memory")
	}
}

func TestEventRepositoryRejectsInvalidBoundsBeforeStore(t *testing.T) {
	backend := &eventStoreStub{}
	repository, _ := NewEventRepository(backend)
	for _, input := range []struct {
		after int64
		limit int
	}{{after: -1, limit: 1}, {after: 0, limit: 0}} {
		if _, err := repository.ListUsageEvents(context.Background(), input.after, input.limit); err == nil {
			t.Fatalf("ListUsageEvents(%d,%d) succeeded", input.after, input.limit)
		}
	}
	if backend.calls != 0 {
		t.Fatalf("store calls = %d", backend.calls)
	}
}

func TestEventRepositoryRejectsDuplicateCursor(t *testing.T) {
	backend := &eventStoreStub{events: []store.JournalEvent{{Cursor: 2}, {Cursor: 2}}}
	repository, _ := NewEventRepository(backend)
	if _, err := repository.ListUsageEvents(context.Background(), 1, 2); err == nil {
		t.Fatal("duplicate cursor batch succeeded")
	}
}

func TestEventRepositoryRejectsNilAndCancellation(t *testing.T) {
	if _, err := NewEventRepository(nil); err == nil {
		t.Fatal("NewEventRepository(nil) succeeded")
	}
	backend := &eventStoreStub{}
	repository, _ := NewEventRepository(backend)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := repository.ListUsageEvents(ctx, 0, 1)
	if !errors.Is(err, context.Canceled) || backend.calls != 0 {
		t.Fatalf("ListUsageEvents() error=%v calls=%d", err, backend.calls)
	}
}

type eventStoreStub struct {
	events []store.JournalEvent
	err    error
	calls  int
}

func (stub *eventStoreStub) ListUsageEvents(context.Context, int64, int) ([]store.JournalEvent, error) {
	stub.calls++
	return append([]store.JournalEvent(nil), stub.events...), stub.err
}

func (stub *eventStoreStub) UsageEventBounds(context.Context) (int64, int64, error) {
	if len(stub.events) == 0 {
		return 0, 0, stub.err
	}
	return stub.events[0].Cursor, stub.events[len(stub.events)-1].Cursor, stub.err
}
