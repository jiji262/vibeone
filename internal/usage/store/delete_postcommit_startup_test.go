package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

func TestOpenRecoversPendingDeleteMaintenance(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	path := appdata.UsageDatabasePath()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	seedQueryFacts(t, db)
	artifact, err := NewBlobStore().Put(ctx, strings.NewReader("delete recovery orphan"))
	if err != nil {
		t.Fatal(err)
	}
	clearPendingArtifacts([]usage.Artifact{artifact})
	if reader, err := NewBlobStore().Open(ctx, artifact.ID); err != nil {
		t.Fatal(err)
	} else {
		_ = reader.Close()
	}
	failDeleteMaintenance(t, ctx, db)
	reader, err := NewBlobStore().Open(ctx, artifact.ID)
	if err != nil {
		t.Fatalf("failed maintenance removed zero-reference CAS before restart: %v", err)
	}
	_ = reader.Close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	reopened.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = reopened.Close() })
	assertDeleteCommitted(t, reopened)
	assertNoDeleteMaintenanceGap(t, reopened)
	assertBucketModelCount(t, reopened, "gpt-5", 0)
	if reader, err := NewBlobStore().Open(ctx, artifact.ID); err == nil {
		_ = reader.Close()
		t.Fatal("startup recovery retained zero-reference CAS blob")
	}
}

func failDeleteMaintenance(t *testing.T, ctx context.Context, db *Store) {
	t.Helper()
	if _, err := db.GetDashboard(ctx, queryTestFilter(), QueryOptions{AggregationVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	result, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-1"},
	}}, DeleteOptions{
		Rebuild:        func(context.Context) error { return errors.New("rebuild failpoint") },
		GarbageCollect: func(context.Context, *sql.DB) error { return errors.New("gc failpoint") },
	})
	if err != nil || !result.MaintenancePending {
		t.Fatalf("Delete() result = %#v, err=%v", result, err)
	}
	assertDeleteCommitted(t, db)
	assertDeleteMaintenanceGap(t, db)
	assertBucketModelCount(t, db, "gpt-5", 1)
}

func TestOpenKeepsStoreUsableWhenDeleteRecoveryFails(t *testing.T) {
	setUsageHome(t)
	path := t.TempDir() + "/usage.db"
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	if err := db.recordDeleteMaintenanceGap(context.Background(), nowUTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`INSERT INTO bucket_cache_timezones
		(timezone,aggregation_version,created_at) VALUES ('Invalid/Timezone','v1',1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open() error = %v, want usable store with visible marker", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	// 等重开触发的恢复真正跑完(并失败)后再断言,否则可能在恢复之前就断言了标记还在。
	reopened.AwaitStartupMaintenance()
	assertDeleteMaintenanceGap(t, reopened)
	if _, err := reopened.GetHealth(context.Background()); err != nil {
		t.Fatalf("GetHealth() after recovery failure: %v", err)
	}
}

func TestStartupDeleteMaintenanceContextIsBoundedAndCancelable(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := deleteStartupMaintenanceContext(parent)
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("startup maintenance context has no deadline")
	}
	cancelParent()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("startup maintenance context error = %v, want canceled", ctx.Err())
	}
}

func TestDeleteMaintenanceVersionClearPreservesNewerMarker(t *testing.T) {
	db := openTestStore(t)
	at := nowUTC()
	if err := db.recordDeleteMaintenanceGap(context.Background(), at); err != nil {
		t.Fatal(err)
	}
	old, pending, err := db.deleteMaintenanceMarker(context.Background())
	if err != nil || !pending {
		t.Fatalf("old marker = %d/%v, err=%v", old, pending, err)
	}
	if err := db.recordDeleteMaintenanceGap(context.Background(), at); err != nil {
		t.Fatal(err)
	}
	newer, pending, err := db.deleteMaintenanceMarker(context.Background())
	if err != nil || !pending || newer <= old {
		t.Fatalf("new marker = %d/%v, old=%d, err=%v", newer, pending, old, err)
	}
	if err := db.clearDeleteMaintenanceGapVersion(context.Background(), old); err != nil {
		t.Fatalf("clear old marker error = %v", err)
	}
	assertDeleteMaintenanceGap(t, db)
}

func TestDeleteMaintenanceVersionClearAlreadyCompletedIsNoop(t *testing.T) {
	db := openTestStore(t)
	if err := db.recordDeleteMaintenanceGap(context.Background(), nowUTC()); err != nil {
		t.Fatal(err)
	}
	marker, pending, err := db.deleteMaintenanceMarker(context.Background())
	if err != nil || !pending {
		t.Fatalf("marker = %d/%v, err=%v", marker, pending, err)
	}
	if err := db.clearDeleteMaintenanceGapVersion(context.Background(), marker); err != nil {
		t.Fatal(err)
	}
	if err := db.clearDeleteMaintenanceGapVersion(context.Background(), marker); err != nil {
		t.Fatalf("completed version clear error = %v", err)
	}
	assertNoDeleteMaintenanceGap(t, db)
}

func TestDeleteReportsPendingWhenMaintenanceAdvancesMarker(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	if err := db.recordDeleteMaintenanceGap(context.Background(), nowUTC()); err != nil {
		t.Fatal(err)
	}
	advance := func(context.Context) error {
		return db.recordDeleteMaintenanceGap(context.Background(), nowUTC())
	}
	result, err := db.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-1"},
	}}, DeleteOptions{Rebuild: advance, GarbageCollect: func(context.Context, *sql.DB) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if !result.MaintenancePending || result.MaintenanceAction != deleteMaintenanceAction {
		t.Fatalf("Delete() result = %#v, want advanced maintenance marker pending", result)
	}
	assertDeleteMaintenanceGap(t, db)
}

func TestOpenReconcilesCASWithoutDeleteMarker(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	path := appdata.UsageDatabasePath()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	artifact, err := NewBlobStore().Put(ctx, strings.NewReader("unrelated orphan"))
	if err != nil {
		t.Fatal(err)
	}
	clearPendingArtifacts([]usage.Artifact{artifact})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	reopened.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = reopened.Close() })
	if reader, err := NewBlobStore().Open(ctx, artifact.ID); err == nil {
		_ = reader.Close()
		t.Fatal("startup retained crash-only CAS orphan without delete marker")
	}
}

func assertBucketModelCount(t *testing.T, db *Store, model string, want int) {
	t.Helper()
	var count int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM usage_buckets WHERE model=?`, model).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("cached buckets for model %q = %d, want %d", model, count, want)
	}
}
