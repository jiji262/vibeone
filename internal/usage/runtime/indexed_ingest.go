package runtime

import (
	"context"
	"errors"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/realtime"
)

// IndexedIngest synchronously drains search jobs created by the current batch.
type IndexedIngest struct {
	next    collector.IngestStore
	indexer *IncrementalIndexer
}

func NewIndexedIngest(next collector.IngestStore, indexer *IncrementalIndexer) (*IndexedIngest, error) {
	if next == nil || indexer == nil {
		return nil, errors.New("indexed ingest dependencies are required")
	}
	return &IndexedIngest{next: next, indexer: indexer}, nil
}

func (ingest *IndexedIngest) Ingest(ctx context.Context, batch usage.IngestBatch) error {
	if err := ingest.next.Ingest(ctx, batch); err != nil {
		return err
	}
	ids := make([]string, 0, len(batch.Artifacts))
	for _, artifact := range batch.Artifacts {
		ids = append(ids, artifact.ID)
	}
	return ingest.indexer.IndexArtifacts(ctx, ids)
}

// RecordDiagnosticGap forwards durable capture diagnostics without indexing.
func (ingest *IndexedIngest) RecordDiagnosticGap(ctx context.Context, gap usage.DataGap) error {
	recorder, ok := ingest.next.(realtime.DiagnosticGapRecorder)
	if !ok {
		return errors.New("indexed ingest diagnostic gap recorder is unavailable")
	}
	return recorder.RecordDiagnosticGap(ctx, gap)
}

func (ingest *IndexedIngest) LoadCheckpoint(ctx context.Context, collectorID, scope string) (usage.CollectorCheckpoint, bool, error) {
	return ingest.next.LoadCheckpoint(ctx, collectorID, scope)
}

func (ingest *IndexedIngest) IsTombstoned(ctx context.Context, identity string) (bool, error) {
	return ingest.next.IsTombstoned(ctx, identity)
}

func (ingest *IndexedIngest) RecordCollectorOutcome(ctx context.Context, report usage.CollectReport, health usage.SourceHealth, gaps []usage.DataGap) error {
	return ingest.next.RecordCollectorOutcome(ctx, report, health, gaps)
}

var _ collector.IngestStore = (*IndexedIngest)(nil)
var _ realtime.IngestClient = (*IndexedIngest)(nil)
var _ realtime.DiagnosticGapRecorder = (*IndexedIngest)(nil)

// RecordScanProgress forwards intermediate scan progress to the wrapped store.
// Without this pass-through collector.NewCoordinator cannot detect the sink
// behind the pricing/indexing wrappers and the progress strip stays frozen.
func (ingest *IndexedIngest) RecordScanProgress(ctx context.Context, report usage.CollectReport) error {
	if sink, ok := ingest.next.(collector.ScanProgressSink); ok {
		return sink.RecordScanProgress(ctx, report)
	}
	return nil
}
