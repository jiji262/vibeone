package collector

import (
	"context"
	"errors"
	"sync"
	"time"

	"cursor/internal/usage"
)

const defaultCandidateBatchSize = 64

// scanProgressInterval throttles intermediate usage:scan-progress publishing.
const scanProgressInterval = time.Second

// ScanProgressSink receives throttled intermediate progress while a source is
// being scanned. It is optional: stores that do not implement it only get the
// terminal RecordCollectorOutcome, which is how the dashboard progress strip
// ended up frozen at 0 for the whole first scan.
type ScanProgressSink interface {
	RecordScanProgress(context.Context, usage.CollectReport) error
}

// Coordinator orders collectors and persists only store-committed checkpoints.
type Coordinator struct {
	store      IngestStore
	collectors []Collector
	now        func() time.Time
	producerID string
	batchSize  int
	runGate    chan struct{}
	guardMu    sync.RWMutex
	spaceGuard *BackfillSpaceGuard
	progress   ScanProgressSink
}

func NewCoordinator(store IngestStore, collectors ...Collector) *Coordinator {
	coordinator := &Coordinator{
		store: store, collectors: append([]Collector(nil), collectors...),
		now: time.Now, producerID: "usage-agent", batchSize: defaultCandidateBatchSize,
		runGate: make(chan struct{}, 1),
	}
	coordinator.runGate <- struct{}{}
	if sink, ok := store.(ScanProgressSink); ok {
		coordinator.progress = sink
	}
	return coordinator
}

// Run scans every enabled source and records one report and health snapshot each.
func (coordinator *Coordinator) Run(ctx context.Context, settings usage.Settings) ([]usage.CollectReport, error) {
	if err := coordinator.acquireRun(ctx); err != nil {
		return nil, err
	}
	defer coordinator.releaseRun()
	if coordinator.store == nil {
		return nil, errors.New("collector coordinator requires an ingest store")
	}
	var reports []usage.CollectReport
	var runErrors []error
	for _, source := range coordinator.collectors {
		if !sourceEnabled(source.ID(), settings) {
			continue
		}
		report, err := coordinator.runCollector(ctx, source, settings)
		reports = append(reports, report)
		if err != nil {
			runErrors = append(runErrors, err)
			if isContextError(err) {
				return reports, errors.Join(runErrors...)
			}
		}
	}
	return reports, errors.Join(runErrors...)
}
