package runtime

import (
	"context"
	"fmt"

	"cursor/internal/appdata"
	"cursor/internal/usage/collector"
)

// NewProductionBackfillSpaceGuard builds the production metadata-only preflight.
func NewProductionBackfillSpaceGuard() *collector.BackfillSpaceGuard {
	return &collector.BackfillSpaceGuard{
		UsageDataRoot: appdata.UsageDataRootPath(),
		DiskStat:      productionDiskStat,
		Estimator:     productionBackfillEstimator,
	}
}

func productionBackfillEstimator(ctx context.Context, candidate collector.Candidate) (uint64, error) {
	if err := contextError(ctx); err != nil {
		return 0, err
	}
	if candidate.Size < 0 {
		return 0, fmt.Errorf("backfill candidate size %d is negative", candidate.Size)
	}
	return uint64(candidate.Size), nil
}

func productionDiskStat(ctx context.Context, path string) (uint64, error) {
	if err := contextError(ctx); err != nil {
		return 0, err
	}
	free, err := platformDiskFreeBytes(path)
	if err != nil {
		return 0, fmt.Errorf("read usage storage availability: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return free, nil
}
