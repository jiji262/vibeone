package store

import (
	"context"
	"database/sql"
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
	if canceledRecoveryBudget >= deleteStartupTimeout {
		t.Fatalf("budget %s cannot tell marker write from startup maintenance", canceledRecoveryBudget)
	}
	probe := probeStartupReconcileContext(db)
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	db.recoverMaintenanceOnOpen(parent)
	if elapsed := time.Since(started); elapsed > canceledRecoveryBudget {
		t.Fatalf("canceled startup recovery took %s, want <= %s", elapsed, canceledRecoveryBudget)
	}
	// 夹具的 CAS 是空的,取消没传到对账也只多花几十毫秒,计时测不出;直接看对账拿到的 ctx。
	if !probe.called || !errors.Is(probe.ctxErr, context.Canceled) {
		t.Fatalf("startup reconcile called=%v ctx err=%v, want caller cancellation", probe.called, probe.ctxErr)
	}
	assertDeleteMaintenanceGap(t, db)
	assertStartupReconcileGap(t, db, true)
	if _, err := db.GetHealth(context.Background()); err != nil {
		t.Fatalf("GetHealth() after canceled startup recovery: %v", err)
	}
}

// canceledRecoveryBudget 是已取消的启动恢复的耗时上限。取消后唯一允许花时间的是经
// WithoutCancel 的启动对账标记写入(产品上限 deleteMarkerTimeout);要防的是取消没传到
// 对账与重建、跑满 deleteStartupTimeout。预算取两者之间,两头都由产品常量推导。
const canceledRecoveryBudget = 2 * deleteMarkerTimeout

// reconcileCtxProbe 记录启动恢复调用对账时 ctx 的状态。
type reconcileCtxProbe struct {
	called bool
	ctxErr error
}

// probeStartupReconcileContext 包住 db.reconcile,记录调用时的 ctx 后仍委托真实对账。
// 必须在 AwaitStartupMaintenance 之后调用,否则会与后台维护竞争这个字段。
func probeStartupReconcileContext(db *Store) *reconcileCtxProbe {
	probe := &reconcileCtxProbe{}
	realReconcile := db.reconcile
	db.reconcile = func(ctx context.Context, sqlDB *sql.DB) (ReconcileReport, error) {
		probe.called, probe.ctxErr = true, ctx.Err()
		return realReconcile(ctx, sqlDB)
	}
	return probe
}
