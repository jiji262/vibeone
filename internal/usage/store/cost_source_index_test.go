package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// 索引只为加速社区价模型统计:放进迁移会让升级后首次开库多阻塞 6~7 秒(真机 54 万行实测),
// 所以迁移只加列,索引交给开库后的后台维护。
func TestCostSourceMigrationLeavesIndexToBackgroundMaintenance(t *testing.T) {
	db := openPathForTest(t, filepath.Join(t.TempDir(), "private", "usage.db"))
	t.Cleanup(func() { _ = db.Close() })
	downgradeToPreCostSource(t, db)
	tx, err := db.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateCostSource(context.Background(), tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	assertColumns(t, db.db, "network_attempts", "cost_source")
	if hasIndexPrefix(t, db.db, "network_attempts", []string{"cost_source", "id"}) {
		t.Fatal("migration built the cost_source index synchronously")
	}
	if err := db.ensureCostSourceIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !hasIndexPrefix(t, db.db, "network_attempts", []string{"cost_source", "id"}) {
		t.Fatal("background maintenance did not build the cost_source index")
	}
}

// 关库或退出时后台维护被取消:不建索引、不报假错误,下次开库再建。
func TestCostSourceIndexBuildStopsOnCancel(t *testing.T) {
	db := openPathForTest(t, filepath.Join(t.TempDir(), "private", "usage.db"))
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.db.Exec(`DROP INDEX network_attempts_cost_source_idx`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := db.ensureCostSourceIndex(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled build err = %v, want context.Canceled", err)
	}
	if hasIndexPrefix(t, db.db, "network_attempts", []string{"cost_source", "id"}) {
		t.Fatal("cancelled build still created the index")
	}
}
