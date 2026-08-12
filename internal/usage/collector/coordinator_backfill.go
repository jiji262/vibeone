package collector

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"

	"cursor/internal/usage"
)

const backfillLowSpaceAction = "free usage storage to resume backfill"

// DiskStat returns free bytes for the configured Usage data root.
type DiskStat func(context.Context, string) (uint64, error)

// BackfillEstimator estimates new durable bytes from candidate metadata only.
type BackfillEstimator func(context.Context, Candidate) (uint64, error)

// BackfillSpaceGuard configures the metadata-only low-space preflight.
type BackfillSpaceGuard struct {
	UsageDataRoot string
	DiskStat      DiskStat
	Estimator     BackfillEstimator
}

// BackfillCandidateProvider overrides age-based phase classification.
type BackfillCandidateProvider interface {
	IsBackfillCandidate(Candidate) bool
}

// ConfigureBackfillSpaceGuard installs a guard before coordinator runs.
func (coordinator *Coordinator) ConfigureBackfillSpaceGuard(guard BackfillSpaceGuard) error {
	if !filepath.IsAbs(guard.UsageDataRoot) || guard.DiskStat == nil || guard.Estimator == nil {
		return errors.New("backfill space guard requires an absolute root, disk stat, and estimator")
	}
	coordinator.guardMu.Lock()
	defer coordinator.guardMu.Unlock()
	coordinator.spaceGuard = &guard
	return nil
}

func requiredBackfillBytes(estimated uint64) (uint64, error) {
	overhead := estimated / 4
	if estimated%4 != 0 {
		overhead++
	}
	if estimated > math.MaxUint64-overhead {
		return 0, errors.New("backfill required byte estimate overflows")
	}
	return estimated + overhead, nil
}

func (guard BackfillSpaceGuard) measureBatch(ctx context.Context, targets []scanTarget) (uint64, uint64, error) {
	estimated, err := guard.estimateBatch(ctx, targets)
	if err != nil {
		return 0, 0, err
	}
	required, err := requiredBackfillBytes(estimated)
	if err != nil {
		return 0, 0, err
	}
	free, err := guard.DiskStat(ctx, guard.UsageDataRoot)
	return free, required, err
}

func (guard BackfillSpaceGuard) estimateBatch(ctx context.Context, targets []scanTarget) (uint64, error) {
	var total uint64
	for _, target := range targets {
		if !target.backfill {
			continue
		}
		estimated, err := guard.Estimator(ctx, target.candidate)
		if err != nil {
			return 0, fmt.Errorf("estimate backfill bytes: %w", err)
		}
		if estimated > math.MaxUint64-total {
			return 0, errors.New("backfill batch estimate overflows")
		}
		total += estimated
	}
	return total, nil
}

func (coordinator *Coordinator) preflightBackfillBatch(ctx context.Context, sourceID string, targets []scanTarget) (*usage.DataGap, error) {
	coordinator.guardMu.RLock()
	guard := coordinator.spaceGuard
	coordinator.guardMu.RUnlock()
	if guard == nil || !containsBackfill(targets) {
		return nil, nil
	}
	free, required, err := guard.measureBatch(ctx, targets)
	if err != nil || free >= required {
		return nil, err
	}
	detail := fmt.Errorf("free_bytes=%d required_bytes=%d", free, required)
	candidate := firstBackfillCandidate(targets)
	return coordinator.gap(sourceID, candidate, GapReasonBackfillLowSpace, &GapError{
		Reason: GapReasonBackfillLowSpace, Recoverable: true, Action: backfillLowSpaceAction, Err: detail,
	}), nil
}

func containsBackfill(targets []scanTarget) bool {
	for _, target := range targets {
		if target.backfill {
			return true
		}
	}
	return false
}

func firstBackfillCandidate(targets []scanTarget) Candidate {
	for _, target := range targets {
		if target.backfill {
			return target.candidate
		}
	}
	return Candidate{}
}
