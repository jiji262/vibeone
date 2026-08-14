package forwarder

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readDoc(t *testing.T, path string) usageFileDocument {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read usage file: %v", err)
	}
	var doc usageFileDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode usage file: %v", err)
	}
	return doc
}

func modelBucket(doc usageFileDocument, model string) (usageFileModel, bool) {
	for _, item := range doc.Models {
		if item.Model == model {
			return item, true
		}
	}
	return usageFileModel{}, false
}

func TestUpsertEventAggregatesByModel(t *testing.T) {
	root := t.TempDir()
	store := NewUsageFileStore(root)
	at := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)

	if err := store.UpsertEvent(usageFileEvent{
		EventID: "a", Kind: usageEventKindProvider, At: at,
		Model: "claude-opus-5", Provider: "Anthropic 官方",
		InputTokens: 100, OutputTokens: 20, CacheReadTokens: 300, UsagePresent: true,
	}); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := store.UpsertEvent(usageFileEvent{
		EventID: "b", Kind: usageEventKindProvider, At: at,
		Model: "gpt-5.2", Provider: "OpenAI 官方",
		InputTokens: 10, OutputTokens: 2, UsagePresent: true,
	}); err != nil {
		t.Fatalf("upsert b: %v", err)
	}

	doc := readDoc(t, filepath.Join(root, usageFileName))
	opus, ok := modelBucket(doc, "claude-opus-5")
	if !ok {
		t.Fatalf("models = %+v, want a claude-opus-5 bucket", doc.Models)
	}
	if opus.ProviderCalls != 1 || opus.InputTokens != 100 || opus.CacheReadTokens != 300 {
		t.Fatalf("opus bucket = %+v", opus)
	}
	if opus.Provider != "Anthropic 官方" {
		t.Fatalf("opus provider = %q", opus.Provider)
	}
	if opus.TotalTokens != 420 {
		t.Fatalf("opus total tokens = %d, want 420", opus.TotalTokens)
	}
	if len(doc.Daily) != 1 || len(doc.Daily[0].Models) != 2 {
		t.Fatalf("daily models = %+v, want both models on 2026-08-14", doc.Daily)
	}
}

func TestUpsertEventMovesTokensWhenModelChanges(t *testing.T) {
	root := t.TempDir()
	store := NewUsageFileStore(root)
	at := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)

	base := usageFileEvent{
		EventID: "a", Kind: usageEventKindProvider, At: at,
		Model: "gpt-5.2", InputTokens: 100, UsagePresent: true,
	}
	if err := store.UpsertEvent(base); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	// 同一个 event 被改写成另一个模型：旧模型必须被减回去，否则总量会翻倍。
	moved := base
	moved.Model = "claude-opus-5"
	moved.InputTokens = 150
	if err := store.UpsertEvent(moved); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}

	doc := readDoc(t, filepath.Join(root, usageFileName))
	if old, ok := modelBucket(doc, "gpt-5.2"); ok && (old.InputTokens != 0 || old.ProviderCalls != 0) {
		t.Fatalf("old model bucket not reverted: %+v", old)
	}
	current, ok := modelBucket(doc, "claude-opus-5")
	if !ok || current.InputTokens != 150 || current.ProviderCalls != 1 {
		t.Fatalf("new model bucket = %+v ok=%v", current, ok)
	}
	if doc.Totals.InputTokens != 150 || doc.Totals.ProviderCalls != 1 {
		t.Fatalf("totals = %+v", doc.Totals)
	}
}

func TestUpsertEventWithoutModelKeepsTotals(t *testing.T) {
	root := t.TempDir()
	store := NewUsageFileStore(root)
	at := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)

	// 回合事件没有模型，只应进总计与按日，不该造出一个空名模型桶。
	if err := store.UpsertEvent(usageFileEvent{
		EventID: "t", Kind: usageEventKindTurn, Status: usageTurnStatusDone, At: at,
	}); err != nil {
		t.Fatalf("upsert turn: %v", err)
	}

	doc := readDoc(t, filepath.Join(root, usageFileName))
	if len(doc.Models) != 0 {
		t.Fatalf("models = %+v, want empty for turn events", doc.Models)
	}
	if doc.Totals.TurnsTotal != 1 || doc.Totals.ValidTurnsTotal != 1 {
		t.Fatalf("totals = %+v", doc.Totals)
	}
}
