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
	// 只入队不消费:store.Ingest 已把待索引工作写进持久 job 表,这里不再同步
	// IndexArtifacts。全文索引曾在扫描关键路径上逐批执行(且与 ingest 抢同一把
	// usageMutationMu),是首扫 vibe-usage 没有的最大额外成本之一;挪到扫描结束后
	// 由 DrainSearchIndex 统一消费,搜索晚一步可用,dashboard 不依赖它。
	return ingest.next.Ingest(ctx, batch)
}

// ListCheckpointScopes 透传:排序用的可选能力,不透传 coordinator 探不到。
func (ingest *IndexedIngest) ListCheckpointScopes(ctx context.Context, collectorID string) (map[string]struct{}, error) {
	lister, ok := ingest.next.(collector.CheckpointScopeLister)
	if !ok {
		return nil, nil
	}
	return lister.ListCheckpointScopes(ctx, collectorID)
}

// ListCheckpoints 透传:跳过循环批量预加载 checkpoint,不透传生产链会退回逐文件点查。
func (ingest *IndexedIngest) ListCheckpoints(ctx context.Context, collectorID string) (map[string]usage.CollectorCheckpoint, error) {
	lister, ok := ingest.next.(collector.CheckpointBulkLister)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return lister.ListCheckpoints(ctx, collectorID)
}

// ListTombstones 透传:跳过循环批量预加载墓碑,不透传生产链会退回逐文件点查。
func (ingest *IndexedIngest) ListTombstones(ctx context.Context) (map[string]struct{}, error) {
	lister, ok := ingest.next.(collector.TombstoneBulkLister)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return lister.ListTombstones(ctx)
}

// DrainSearchIndex 消费堆积的搜索索引 job;扫描收尾与启动恢复共用。
func (ingest *IndexedIngest) DrainSearchIndex(ctx context.Context) error {
	return ingest.indexer.DrainPending(ctx)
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
