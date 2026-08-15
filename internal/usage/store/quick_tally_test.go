package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

func quickRow(path, model string, at time.Time, input int64) usage.QuickTallyRow {
	return usage.QuickTallyRow{Path: path, SourceTool: "claude-code", Model: model,
		Project: "demo", Terminal: "zsh", BucketStart: at,
		InputTokens: input, OutputTokens: 40, CacheReadTokens: 200}
}

// 快速通道:轻解析的桶行在完整管线消化该文件前顶进 dashboard,让首扫几分钟内出数。
func TestQuickTallyRowsSurfaceInDashboardUntilCheckpointed(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx := context.Background()
	at := time.Date(2026, 8, 9, 9, 0, 0, 0, time.UTC)

	if err := db.ReplaceQuickTally(ctx, "claude-code", []usage.QuickTallyRow{
		quickRow("/home/.claude/projects/a/s1.jsonl", "claude-opus-5", at, 1000),
		quickRow("/home/.claude/projects/b/s2.jsonl", "gpt-5.5", at.Add(30*time.Minute), 500),
	}); err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	models := map[string]bool{}
	for _, ranking := range dashboard.Rankings {
		if ranking.Dimension == "model" {
			models[ranking.Key] = true
		}
	}
	if !models["claude-opus-5"] || !models["gpt-5.5"] {
		t.Fatalf("quick tally models missing from rankings: %v", models)
	}
	var tokens float64
	for _, kpi := range dashboard.Kpis {
		if kpi.Key == "tokens" {
			tokens = kpi.Value
		}
	}
	// seedQueryFacts 的事实 + quick 的 (1000+40+200)+(500+40+200) = 1980
	if tokens < 1980 {
		t.Fatalf("kpi tokens = %v, want quick tally included", tokens)
	}
}

// 完整管线消化文件(checkpoint 落地)后,该文件的 quick 行必须让位,否则重复计数。
func TestQuickTallyExcludesCheckpointedFiles(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx := context.Background()
	at := time.Date(2026, 8, 9, 9, 0, 0, 0, time.UTC)
	path := "/home/.claude/projects/a/s1.jsonl"

	if err := db.ReplaceQuickTally(ctx, "claude-code", []usage.QuickTallyRow{
		quickRow(path, "claude-opus-5", at, 1000),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(ctx, usage.IngestBatch{Status: usage.CollectStatusComplete,
		Checkpoint: &usage.CollectorCheckpoint{CollectorID: "claude-code", Scope: "s1",
			Path: path, Offset: 100, UpdatedAt: at}}); err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ranking := range dashboard.Rankings {
		if ranking.Dimension == "model" && ranking.Key == "claude-opus-5" {
			t.Fatalf("checkpointed file still contributes quick rows: %+v", ranking)
		}
	}
}
