package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestRuntimeGapSinkPersistsStableSequenceAndRawGaps(t *testing.T) {
	store := &gapStoreStub{gaps: make(map[string]usage.DataGap)}
	health := NewRuntimeHealth()
	sink, err := NewRuntimeGapSink(store, health)
	if err != nil {
		t.Fatal(err)
	}
	sequence := realtime.SequenceGap{ProducerID: "relay-p", SourceID: "relay", SequenceStart: 4, SequenceEnd: 6,
		Reason: "relay_queue_full", Exact: true, From: time.Unix(4, 0), To: time.Unix(6, 0)}
	if err := sink.RecordSequenceGap(context.Background(), sequence); err != nil {
		t.Fatal(err)
	}
	if err := sink.RecordSequenceGap(context.Background(), sequence); err != nil {
		t.Fatal(err)
	}
	raw := otel.RawBodyGap{Path: "/private/secret/request.json", Reason: "file_unreadable", Action: "retry_next_poll", Recoverable: true}
	if err := sink.RecordRawBodyGap(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if len(store.gaps) != 2 {
		t.Fatalf("gaps = %#v", store.gaps)
	}
	for _, gap := range store.gaps {
		if gap.Reason == "relay_queue_full" && !gap.Exact {
			t.Fatalf("sequence gap exactness = %#v", gap)
		}
		if gap.Reason == "file_unreadable" && gap.Action != "retry_next_poll" {
			t.Fatalf("raw gap = %#v", gap)
		}
		if gap.Reason == "file_unreadable" && gap.ID == "" {
			t.Fatal("raw gap lacks stable identity")
		}
	}
}

func TestRuntimeGapSinkFailureKeepsRecoverableHealth(t *testing.T) {
	health := NewRuntimeHealth()
	sink, err := NewRuntimeGapSink(&gapStoreStub{err: errors.New("disk unavailable")}, health)
	if err != nil {
		t.Fatal(err)
	}
	if err := sink.RecordSequenceGap(context.Background(), realtime.SequenceGap{ProducerID: "relay", SourceID: "relay", SequenceStart: 1, SequenceEnd: 1, Reason: "relay_queue_full"}); err == nil {
		t.Fatal("sink failure returned nil")
	}
	projected := health.Project(usage.AgentHealth{})
	if !projected.Recoverable || projected.LastError != "runtime_gap_persist_failed" {
		t.Fatalf("health = %#v", projected)
	}
}

func TestRuntimeGapSinkRawCallbackRecordsFailure(t *testing.T) {
	health := NewRuntimeHealth()
	sink, err := NewRuntimeGapSink(&gapStoreStub{err: errors.New("write failed")}, health)
	if err != nil {
		t.Fatal(err)
	}
	sink.RawBodyCallback()(context.Background(), otel.RawBodyGap{Reason: "durable_write", Recoverable: true})
	if got := health.Project(usage.AgentHealth{}); !got.Recoverable || got.LastError != "raw_body_gap_persist_failed" {
		t.Fatalf("health = %#v", got)
	}
}

type gapStoreStub struct {
	mu   sync.Mutex
	gaps map[string]usage.DataGap
	err  error
}

func (store *gapStoreStub) RecordDiagnosticGap(_ context.Context, gap usage.DataGap) error {
	if store.err != nil {
		return store.err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	store.gaps[gap.ID] = gap
	return nil
}

func TestRuntimeHealthProjectsOverlayAndRawCursors(t *testing.T) {
	health := NewRuntimeHealth()
	health.SetOverlayCursor("overlay-42")
	health.SetRawCursor("raw-42")
	projected := health.Project(usage.AgentHealth{})
	if projected.OverlayCursor != "overlay-42" || projected.RawCursor != "raw-42" {
		t.Fatalf("health = %#v", projected)
	}
}
