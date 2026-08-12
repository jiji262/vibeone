package runtime

import (
	"context"
	"errors"
	"os"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage/collector"
)

func TestProductionBackfillSpaceGuardUsesUsageRootAndMetadata(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	guard := NewProductionBackfillSpaceGuard()
	if guard == nil || guard.UsageDataRoot != appdata.UsageDataRootPath() {
		t.Fatalf("guard root = %#v, want %q", guard, appdata.UsageDataRootPath())
	}
	candidate := collector.Candidate{Path: "/missing/private-payload", Size: 4096}
	estimated, err := guard.Estimator(context.Background(), candidate)
	if err != nil || estimated != 4096 {
		t.Fatalf("metadata estimate = %d, %v; want 4096", estimated, err)
	}
}

func TestProductionDiskStatReportsFreeBytesAndCancellation(t *testing.T) {
	root := t.TempDir()
	free, err := productionDiskStat(context.Background(), root)
	if err != nil || free == 0 {
		t.Fatalf("disk stat = %d, %v", free, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := productionDiskStat(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled disk stat error = %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal(err)
	}
}

func TestProductionBackfillEstimatorRejectsInvalidMetadata(t *testing.T) {
	if _, err := productionBackfillEstimator(context.Background(), collector.Candidate{Size: -1}); err == nil {
		t.Fatal("negative candidate size accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := productionBackfillEstimator(ctx, collector.Candidate{Size: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled estimate error = %v", err)
	}
}
