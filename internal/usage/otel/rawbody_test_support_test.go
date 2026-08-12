package otel

import (
	"context"
	"sync"
	"testing"

	"cursor/internal/usage/realtime"
)

type rawBodyTestSequencer struct {
	mu       sync.Mutex
	sequence uint64
}

func newRawBodyTestSequencer() *rawBodyTestSequencer { return &rawBodyTestSequencer{} }
func (*rawBodyTestSequencer) ProducerID() string     { return "raw-body-producer" }
func (sequencer *rawBodyTestSequencer) NextSequence() uint64 {
	sequencer.mu.Lock()
	defer sequencer.mu.Unlock()
	sequencer.sequence++
	return sequencer.sequence
}

type fixedRawBodySequencer struct {
	producerID string
	sequence   uint64
}

func (sequencer fixedRawBodySequencer) ProducerID() string   { return sequencer.producerID }
func (sequencer fixedRawBodySequencer) NextSequence() uint64 { return sequencer.sequence }

type memoryCursorStore struct {
	mu        sync.Mutex
	entries   map[string]RawBodyCursor
	sequences map[string]uint64
}

func newMemoryCursorStore() *memoryCursorStore {
	return &memoryCursorStore{entries: make(map[string]RawBodyCursor), sequences: make(map[string]uint64)}
}
func (store *memoryCursorStore) Contains(_ context.Context, cursor RawBodyCursor) (bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	_, ok := store.entries[cursorKey(cursor)]
	return ok, nil
}
func (store *memoryCursorStore) Save(_ context.Context, cursor RawBodyCursor) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.entries[cursorKey(cursor)] = cursor
	return nil
}
func (store *memoryCursorStore) LoadSequence(_ context.Context, cursor RawBodyCursor) (uint64, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	sequence, ok := store.sequences[cursorKey(cursor)]
	return sequence, ok, nil
}
func (store *memoryCursorStore) ReserveSequence(_ context.Context, cursor RawBodyCursor, candidate uint64) (uint64, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := cursorKey(cursor)
	if sequence, ok := store.sequences[key]; ok {
		return sequence, nil
	}
	store.sequences[key] = candidate
	return candidate, nil
}
func (store *memoryCursorStore) count() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return len(store.entries)
}

type recordingDurableSink struct {
	mu        sync.Mutex
	submitted []realtime.CaptureEnvelope
	fail      error
}

func (sink *recordingDurableSink) SubmitDurable(_ context.Context, envelope realtime.CaptureEnvelope) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.fail != nil {
		return sink.fail
	}
	sink.submitted = append(sink.submitted, envelope)
	return nil
}
func (sink *recordingDurableSink) setFailure(err error) {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.fail = err
}
func (sink *recordingDurableSink) count() int {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return len(sink.submitted)
}
func (sink *recordingDurableSink) only(t *testing.T) realtime.CaptureEnvelope {
	t.Helper()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.submitted) != 1 {
		t.Fatalf("submitted envelopes = %d, want 1", len(sink.submitted))
	}
	return sink.submitted[0]
}
