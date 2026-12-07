package runtime

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
)

type chainProgressStore struct {
	collector.IngestStore
	calls          int
	checkpointHits int
	tombstoneHits  int
}

func (store *chainProgressStore) RecordScanProgress(context.Context, usage.CollectReport) error {
	store.calls++
	return nil
}

func (store *chainProgressStore) ListCheckpoints(context.Context, string) (map[string]usage.CollectorCheckpoint, error) {
	store.checkpointHits++
	return map[string]usage.CollectorCheckpoint{"s1": {Scope: "s1"}}, nil
}

func (store *chainProgressStore) ListTombstones(context.Context) (map[string]struct{}, error) {
	store.tombstoneHits++
	return map[string]struct{}{"t1": {}}, nil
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

func TestIngestWrappersForwardBulkPreloadInterfacesToTheStore(t *testing.T) {
	inner := &chainProgressStore{}
	priced := &PricedIngest{next: &IndexedIngest{next: inner}}
	checkpoints, err := collector.CheckpointBulkLister(priced).ListCheckpoints(context.Background(), usage.SourceClaude)
	if err != nil || len(checkpoints) != 1 || inner.checkpointHits != 1 {
		t.Fatalf("bulk checkpoints = %v, hits=%d, err=%v", checkpoints, inner.checkpointHits, err)
	}
	tombstones, err := collector.TombstoneBulkLister(priced).ListTombstones(context.Background())
	if err != nil || len(tombstones) != 1 || inner.tombstoneHits != 1 {
		t.Fatalf("bulk tombstones = %v, hits=%d, err=%v", tombstones, inner.tombstoneHits, err)
	}

	// 内层不支持批量预加载时必须返回 ErrUnsupported,不能返 (nil, nil) 把协调器骗进空缓存。
	plain := &PricedIngest{next: &IndexedIngest{}}
	if _, err := plain.ListCheckpoints(context.Background(), usage.SourceClaude); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("unsupported ListCheckpoints err = %v, want ErrUnsupported", err)
	}
	if _, err := plain.ListTombstones(context.Background()); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("unsupported ListTombstones err = %v, want ErrUnsupported", err)
	}
}
