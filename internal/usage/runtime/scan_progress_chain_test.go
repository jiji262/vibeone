package runtime

import (
	"context"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
)

type chainProgressStore struct {
	collector.IngestStore
	calls int
}

func (store *chainProgressStore) RecordScanProgress(context.Context, usage.CollectReport) error {
	store.calls++
	return nil
}

// The production ingest chain is store → IndexedIngest → PricedIngest. The
// coordinator type-asserts ScanProgressSink on the outermost wrapper, so both
// wrappers must forward the optional interface for progress to reach SQLite.
func TestIngestWrappersForwardScanProgressToTheStore(t *testing.T) {
	inner := &chainProgressStore{}
	indexed := &IndexedIngest{next: inner}
	priced := &PricedIngest{next: indexed}
	sink, ok := collector.ScanProgressSink(priced), true
	if !ok {
		t.Fatal("wrapped chain does not expose ScanProgressSink")
	}
	if err := sink.RecordScanProgress(context.Background(), usage.CollectReport{}); err != nil {
		t.Fatal(err)
	}
	if inner.calls != 1 {
		t.Fatalf("inner store progress calls = %d, want 1", inner.calls)
	}
}
