package collector

import (
	"context"
	"path/filepath"
	"sort"
	"time"

	"cursor/internal/usage"
)

func (coordinator *Coordinator) acquireRun(ctx context.Context) error {
	select {
	case <-coordinator.runGate:
		return nil
	default:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-coordinator.runGate:
		return nil
	}
}

func (coordinator *Coordinator) releaseRun() {
	coordinator.runGate <- struct{}{}
}

type outcomeRecord struct {
	report    usage.CollectReport
	gaps      []usage.DataGap
	lastError string
	detached  bool
}

func (coordinator *Coordinator) recordOutcomeResilient(ctx context.Context, record outcomeRecord) error {
	if !record.detached && ctx.Err() == nil {
		return coordinator.recordOutcome(ctx, record.report, record.gaps, record.lastError)
	}
	outcomeCtx, cancel := detachedOutcomeContext(ctx)
	defer cancel()
	return coordinator.recordOutcome(outcomeCtx, record.report, record.gaps, record.lastError)
}

func classifyAndOrderTargets(source Collector, candidates []Candidate, cutoff time.Time) []scanTarget {
	targets := make([]scanTarget, 0, len(candidates))
	for _, candidate := range candidates {
		targets = append(targets, scanTarget{
			candidate: candidate,
			backfill:  isBackfillCandidate(source, candidate, cutoff),
		})
	}
	sort.SliceStable(targets, func(left, right int) bool {
		return targetBefore(targets[left], targets[right])
	})
	return targets
}

func targetBefore(left, right scanTarget) bool {
	if left.backfill != right.backfill {
		return !left.backfill
	}
	if !left.candidate.ModifiedAt.Equal(right.candidate.ModifiedAt) {
		return left.candidate.ModifiedAt.After(right.candidate.ModifiedAt)
	}
	return filepath.Clean(left.candidate.Path) < filepath.Clean(right.candidate.Path)
}

func targetBatches(targets []scanTarget, size int) [][]scanTarget {
	if size <= 0 {
		size = defaultCandidateBatchSize
	}
	batches := make([][]scanTarget, 0, (len(targets)+size-1)/size)
	for start := 0; start < len(targets); start += size {
		end := min(start+size, len(targets))
		batches = append(batches, targets[start:end])
	}
	return batches
}
