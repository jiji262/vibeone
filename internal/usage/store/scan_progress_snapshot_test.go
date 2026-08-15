package store

import (
	"context"
	"testing"

	"cursor/internal/usage"
)

// 进度此前只活在事件流里:collector_health/scan_runs 都是终态才写,新打开的页面
// 拿不到"扫描进行中"的快照,要等下一条节流事件——大文件处理中间隔可达分钟级,
// 用户看到的就是"没有进度显示"。RecordScanProgress 必须同时落快照表,
// healthFrom 把新鲜的进行中快照带给 GetHealth/GetDashboard。
func TestScanProgressSnapshotSurvivesInHealth(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx := context.Background()

	if err := db.RecordScanProgress(ctx, usage.CollectReport{
		SourceID: "claude-code", Status: usage.CollectStatusPartial,
		Discovered: 9000, CompletedCandidates: 1405,
	}); err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	progress := dashboard.Health.ScanProgress
	if len(progress) != 1 {
		t.Fatalf("scan progress snapshots = %d, want 1", len(progress))
	}
	if progress[0].SourceID != "claude-code" || progress[0].Discovered != 9000 ||
		progress[0].CompletedCandidates != 1405 {
		t.Fatalf("snapshot = %+v", progress[0])
	}
}

// 扫描完成后快照必须消失,否则横幅永远挂着。
func TestScanProgressSnapshotClearsWhenComplete(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx := context.Background()

	for _, completed := range []int{1405, 9000} {
		if err := db.RecordScanProgress(ctx, usage.CollectReport{
			SourceID: "claude-code", Status: usage.CollectStatusPartial,
			Discovered: 9000, CompletedCandidates: completed,
		}); err != nil {
			t.Fatal(err)
		}
	}
	dashboard, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(dashboard.Health.ScanProgress) != 0 {
		t.Fatalf("completed scan still reported: %+v", dashboard.Health.ScanProgress)
	}
}
