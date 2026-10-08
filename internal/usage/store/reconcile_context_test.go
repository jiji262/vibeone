package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
)

type stepCancelContext struct {
	context.Context
	remaining int
}

func (ctx *stepCancelContext) Err() error {
	if ctx.remaining == 0 {
		return context.Canceled
	}
	ctx.remaining--
	return nil
}

func TestReconcileHonorsCancellationDuringTempTraversal(t *testing.T) {
	setUsageHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	db := openTestStore(t)
	stale := createStaleTemp(t)
	ctx := &stepCancelContext{Context: context.Background(), remaining: 2}
	store := &localBlobStore{now: time.Now, inspect: inspectBlobIntegrity, cache: newBlobSnapshotCache(1, 1024)}
	if _, err := store.Reconcile(ctx, db.db); !errors.Is(err, context.Canceled) {
		t.Fatalf("Reconcile() error = %v, want traversal cancellation", err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("canceled reconcile mutated pending temp: %v", err)
	}
}

func TestScanBlobCASHonorsCancellationDuringTraversal(t *testing.T) {
	setUsageHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	shard := filepath.Join(appdata.UsageBlobsRootPath(), "aa")
	if err := os.MkdirAll(shard, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shard, "ignored.gz"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := &stepCancelContext{Context: context.Background(), remaining: 1}
	if _, err := scanBlobCAS(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("scanBlobCAS() error = %v, want traversal cancellation", err)
	}
}

func TestStartupRecoveryCancellationKeepsMarkerAndStoreUsable(t *testing.T) {
	setUsageHome(t)
	db, err := Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// 先等 Open 触发的后台启动维护结束，否则它会和下面手动调用的恢复抢同一批标记。
	db.AwaitStartupMaintenance()
	if err := db.recordDeleteMaintenanceGap(context.Background(), nowUTC()); err != nil {
		t.Fatal(err)
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	db.recoverMaintenanceOnOpen(parent)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("canceled startup recovery took %s", elapsed)
	}
	assertDeleteMaintenanceGap(t, db)
	assertStartupReconcileGap(t, db, true)
	if _, err := db.GetHealth(context.Background()); err != nil {
		t.Fatalf("GetHealth() after canceled startup recovery: %v", err)
	}
}
