package runtime

import (
	"context"
	"errors"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/realtime"
)

// PricedIngest freezes attempt prices before forwarding one atomic ingest batch.
type PricedIngest struct {
	next    collector.IngestStore
	pricing *Pricing
}

func NewPricedIngest(next collector.IngestStore, adapter *Pricing) (*PricedIngest, error) {
	if next == nil {
		return nil, errors.New("priced ingest requires a downstream store")
	}
	if adapter == nil {
		return nil, errors.New("priced ingest requires pricing")
	}
	return &PricedIngest{next: next, pricing: adapter}, nil
}

func (ingest *PricedIngest) Ingest(ctx context.Context, batch usage.IngestBatch) error {
	priced, err := ingest.pricing.priceIngestBatch(ctx, batch)
	if err != nil {
		return err
	}
	return ingest.next.Ingest(ctx, priced)
}

// RecordDiagnosticGap forwards sanitized runtime diagnostics without pricing.
func (ingest *PricedIngest) RecordDiagnosticGap(ctx context.Context, gap usage.DataGap) error {
	recorder, ok := ingest.next.(realtime.DiagnosticGapRecorder)
	if !ok {
		return errors.New("priced ingest diagnostic gap recorder is unavailable")
	}
	return recorder.RecordDiagnosticGap(ctx, gap)
}

func (ingest *PricedIngest) LoadCheckpoint(
	ctx context.Context, collectorID, scope string,
) (usage.CollectorCheckpoint, bool, error) {
	return ingest.next.LoadCheckpoint(ctx, collectorID, scope)
}

func (ingest *PricedIngest) IsTombstoned(ctx context.Context, identity string) (bool, error) {
	return ingest.next.IsTombstoned(ctx, identity)
}

func (ingest *PricedIngest) RecordCollectorOutcome(
	ctx context.Context,
	report usage.CollectReport,
	health usage.SourceHealth,
	gaps []usage.DataGap,
) error {
	return ingest.next.RecordCollectorOutcome(ctx, report, health, gaps)
}

var _ collector.IngestStore = (*PricedIngest)(nil)
var _ realtime.IngestClient = (*PricedIngest)(nil)
var _ realtime.DiagnosticGapRecorder = (*PricedIngest)(nil)

// RecordScanProgress forwards intermediate scan progress to the wrapped store.
// Without this pass-through collector.NewCoordinator cannot detect the sink
// behind the pricing/indexing wrappers and the progress strip stays frozen.
// ListCheckpointScopes 透传,同 SearchIndexDrainer 的理由。
func (ingest *PricedIngest) ListCheckpointScopes(ctx context.Context, collectorID string) (map[string]struct{}, error) {
	lister, ok := ingest.next.(collector.CheckpointScopeLister)
	if !ok {
		return nil, nil
	}
	return lister.ListCheckpointScopes(ctx, collectorID)
}

// ListCheckpoints 透传:跳过循环批量预加载 checkpoint,不透传生产链会退回逐文件点查。
func (ingest *PricedIngest) ListCheckpoints(ctx context.Context, collectorID string) (map[string]usage.CollectorCheckpoint, error) {
	lister, ok := ingest.next.(collector.CheckpointBulkLister)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return lister.ListCheckpoints(ctx, collectorID)
}

// ListTombstones 透传:跳过循环批量预加载墓碑,不透传生产链会退回逐文件点查。
func (ingest *PricedIngest) ListTombstones(ctx context.Context) (map[string]struct{}, error) {
	lister, ok := ingest.next.(collector.TombstoneBulkLister)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return lister.ListTombstones(ctx)
}

// SearchIndexDrainer 由扫描收尾探测;包装链不透传的话 scanner 探不到内层能力。
type SearchIndexDrainer interface {
	DrainSearchIndex(context.Context) error
}

func (ingest *PricedIngest) DrainSearchIndex(ctx context.Context) error {
	drainer, ok := ingest.next.(SearchIndexDrainer)
	if !ok {
		return nil
	}
	return drainer.DrainSearchIndex(ctx)
}

func (ingest *PricedIngest) RecordScanProgress(ctx context.Context, report usage.CollectReport) error {
	if sink, ok := ingest.next.(collector.ScanProgressSink); ok {
		return sink.RecordScanProgress(ctx, report)
	}
	return nil
}
