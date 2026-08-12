package otel

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

func TestRawBodyEnvelopeSequenceFitsSQLite(t *testing.T) {
	sequencer := newRawBodyTestSequencer()
	watcher := &RawBodyWatcher{producerID: sequencer.ProducerID(), sequencer: sequencer}
	cursor := RawBodyCursor{Identity: "identity-4", Path: "/path", Size: 1, SHA256: fmt.Sprintf("%064x", 4)}
	envelope := watcher.envelope(rawBodyCapture{
		file: rawBodySnapshot{modified: time.Unix(1, 0)}, cursor: cursor, payload: []byte("x"), sequence: 1,
	})
	if envelope.EnvelopeID != "sha256:d0665e8b176b305ad6906f1ba234feb7c0df6d85e792c844b690d9f757d07237" {
		t.Fatalf("dedupe envelope ID = %q", envelope.EnvelopeID)
	}
	if envelope.Sequence != 1 {
		t.Fatalf("sequenced envelope = %d, want 1", envelope.Sequence)
	}
	if _, err := usage.CheckedSequence(envelope.Sequence); err != nil {
		t.Fatalf("raw body sequence rejected by SQLite boundary: %v", err)
	}
}

func TestClaudeRawBodyZeroSequenceDoesNotCommit(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, `{"sequence":"zero"}`)
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	var gaps []RawBodyGap
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024,
		Sequencer: fixedRawBodySequencer{producerID: "raw-body-producer"},
		OnGap:     func(_ context.Context, gap RawBodyGap) { gaps = append(gaps, gap) },
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("zero sequence returned nil")
	}
	assertNoCapture(t, sink, cursors)
	assertGap(t, gaps, "producer_sequence_lease_exhausted")
}

func TestClaudeRawBodyRejectsSequenceAboveSQLiteRange(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, `{"sequence":"overflow"}`)
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	var gaps []RawBodyGap
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024,
		Sequencer: fixedRawBodySequencer{producerID: "raw-body-producer", sequence: uint64(math.MaxInt64) + 1},
		OnGap:     func(_ context.Context, gap RawBodyGap) { gaps = append(gaps, gap) },
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("out-of-range sequence returned nil")
	}
	assertNoCapture(t, sink, cursors)
	assertGap(t, gaps, "producer_sequence_invalid")
}

func TestClaudeRawBodyRestartDoesNotDuplicate(t *testing.T) {
	root := newRawBodyTestRoot(t)
	t.Setenv("HOME", t.TempDir())
	path := writeRawBody(t, root, `{"ok":true}`)
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	firstSequence, err := realtime.OpenProducerSequencer("raw-body-test", 2)
	if err != nil {
		t.Fatal(err)
	}
	first, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024, Sequencer: firstSequence,
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, first)
	pollOK(t, first)
	restartedSequence, err := realtime.OpenProducerSequencer("raw-body-test", 2)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024, Sequencer: restartedSequence,
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, restarted)
	pollOK(t, restarted)
	if err := os.WriteFile(path, []byte(`{"ok":"changed"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pollOK(t, restarted)
	pollOK(t, restarted)
	got := sink.snapshot()
	if len(got) != 2 || got[0].Sequence != 1 || got[1].Sequence != 3 {
		t.Fatalf("restart sequences = %v, want [1 3]", envelopeSequences(got))
	}
	if got[0].ProducerID != got[1].ProducerID || got[0].EnvelopeID == got[1].EnvelopeID {
		t.Fatalf("restart producer/dedupe identity = %#v / %#v", got[0], got[1])
	}
}

func TestClaudeRawBodyCursorWriteRetryReusesSequence(t *testing.T) {
	root := newRawBodyTestRoot(t)
	t.Setenv("HOME", t.TempDir())
	writeRawBody(t, root, `{"retry":"cursor"}`)
	sink := &recordingDurableSink{}
	cursors := &failOnceRawBodyCursorStore{memoryCursorStore: newMemoryCursorStore()}
	firstSequence, err := realtime.OpenProducerSequencer("raw-body-cursor-retry", 2)
	if err != nil {
		t.Fatal(err)
	}
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024, Sequencer: firstSequence,
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("cursor write failure returned nil")
	}
	restartedSequence, err := realtime.OpenProducerSequencer("raw-body-cursor-retry", 2)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024, Sequencer: restartedSequence,
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, restarted)
	pollOK(t, restarted)
	got := sink.snapshot()
	if len(got) != 2 || got[0].Sequence != got[1].Sequence || got[0].EnvelopeID != got[1].EnvelopeID {
		t.Fatalf("cursor retry identities = %#v, want same durable identity", got)
	}
}

func TestClaudeRawBodyCancellationAfterDurableReusesSequence(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, `{"retry":"cancel"}`)
	ctx, cancel := context.WithCancel(context.Background())
	sink := &cancelAfterRawBodySubmitSink{cancel: cancel}
	cursors := newMemoryCursorStore()
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024, Sequencer: newRawBodyTestSequencer(),
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	if err := watcher.Poll(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Poll error = %v, want context canceled", err)
	}
	pollOK(t, watcher)
	got := sink.snapshot()
	if len(got) != 2 || got[0].Sequence != got[1].Sequence || got[0].EnvelopeID != got[1].EnvelopeID {
		t.Fatalf("canceled retry identities = %#v, want same durable identity", got)
	}
}

func (sink *recordingDurableSink) snapshot() []realtime.CaptureEnvelope {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return append([]realtime.CaptureEnvelope(nil), sink.submitted...)
}

func envelopeSequences(envelopes []realtime.CaptureEnvelope) []uint64 {
	sequences := make([]uint64, len(envelopes))
	for index, envelope := range envelopes {
		sequences[index] = envelope.Sequence
	}
	return sequences
}

type failOnceRawBodyCursorStore struct {
	*memoryCursorStore
	failed bool
}

func (store *failOnceRawBodyCursorStore) Save(ctx context.Context, cursor RawBodyCursor) error {
	if !store.failed {
		store.failed = true
		return errors.New("cursor write failed")
	}
	return store.memoryCursorStore.Save(ctx, cursor)
}

type cancelAfterRawBodySubmitSink struct {
	recordingDurableSink
	cancel context.CancelFunc
	done   bool
}

func (sink *cancelAfterRawBodySubmitSink) SubmitDurable(ctx context.Context, envelope realtime.CaptureEnvelope) error {
	if err := sink.recordingDurableSink.SubmitDurable(ctx, envelope); err != nil {
		return err
	}
	if !sink.done {
		sink.done = true
		sink.cancel()
	}
	return nil
}
