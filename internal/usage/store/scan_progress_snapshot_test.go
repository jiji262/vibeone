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
		Discovered: 9000, CompletedCandidates: 1405, Imported: 87,
		PendingWork: true, Phase: "preparing", PreparedCandidates: 320,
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
		progress[0].CompletedCandidates != 1405 || progress[0].Imported != 87 ||
		!progress[0].PendingWork || progress[0].Phase != "preparing" || progress[0].PreparedCandidates != 320 {
		t.Fatalf("snapshot = %+v", progress[0])
	}
}

// 暂停或失败中止时 completed < discovered,终态 RecordCollectorOutcome 必须清掉进行中快照。
func TestRecordCollectorOutcomeClearsInterruptedProgressSnapshot(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if err := db.RecordScanProgress(ctx, usage.CollectReport{
		SourceID: usage.SourceClaude, Status: usage.CollectStatusPartial,
		Discovered: 5000, CompletedCandidates: 200, Imported: 10, PendingWork: true,
	}); err != nil {
		t.Fatal(err)
	}
	outcome := usage.CollectReport{
		ID: "scan-canceled", SourceID: usage.SourceClaude, ProducerID: "usage-agent",
		Status: usage.CollectStatusFailed, Discovered: 5000, CompletedCandidates: 200, Imported: 10,
	}
	health := usage.SourceHealth{
		ID: "claude-health", SourceID: usage.SourceClaude, ProducerID: "usage-agent",
		Status: usage.CollectStatusFailed, LastError: "context canceled",
	}
	if err := db.RecordCollectorOutcome(ctx, outcome, health, nil); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ScanProgress) != 0 {
		t.Fatalf("interrupted scan snapshot leaked into health: %+v", got.ScanProgress)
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
