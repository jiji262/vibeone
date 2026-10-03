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

func providerModelBucket(items []usageFileModel, provider, model string) (usageFileModel, bool) {
	for _, item := range items {
		if item.Provider == provider && item.Model == model {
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

func TestUpsertEventSeparatesSameModelAcrossProviders(t *testing.T) {
	root := t.TempDir()
	store := NewUsageFileStore(root)
	at := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	for _, event := range []usageFileEvent{
		{
			EventID: "openai", Kind: usageEventKindProvider, At: at,
			Provider: " openai ", Model: "shared-model", InputTokens: 100, CacheReadTokens: 20, UsagePresent: true,
		},
		{
			EventID: "anthropic", Kind: usageEventKindProvider, At: at,
			Provider: "anthropic", Model: "shared-model", InputTokens: 40, OutputTokens: 10, UsagePresent: true,
		},
		{
			EventID: "legacy", Kind: usageEventKindProvider, At: at,
			Model: "shared-model", InputTokens: 5, UsagePresent: true,
		},
	} {
		if err := store.UpsertEvent(event); err != nil {
			t.Fatalf("upsert %s: %v", event.EventID, err)
		}
	}

	doc := readDoc(t, filepath.Join(root, usageFileName))
	if len(doc.Models) != 3 {
		t.Fatalf("model buckets = %+v, want provider-specific and legacy buckets", doc.Models)
	}
	openAI, ok := providerModelBucket(doc.Models, "openai", "shared-model")
	if !ok || openAI.ProviderCalls != 1 || openAI.InputTokens != 100 || openAI.CacheReadTokens != 20 {
		t.Fatalf("openai bucket = %+v ok=%v", openAI, ok)
	}
	anthropic, ok := providerModelBucket(doc.Models, "anthropic", "shared-model")
	if !ok || anthropic.ProviderCalls != 1 || anthropic.InputTokens != 40 || anthropic.OutputTokens != 10 {
		t.Fatalf("anthropic bucket = %+v ok=%v", anthropic, ok)
	}
	legacy, ok := providerModelBucket(doc.Models, "", "shared-model")
	if !ok || legacy.ProviderCalls != 1 || legacy.InputTokens != 5 {
		t.Fatalf("legacy bucket = %+v ok=%v", legacy, ok)
	}
	if len(doc.Daily) != 1 || len(doc.Daily[0].Models) != 3 {
		t.Fatalf("daily model buckets = %+v", doc.Daily)
	}
	if doc.Totals.ProviderCalls != 3 || doc.Totals.InputTokens != 145 || doc.Totals.OutputTokens != 10 || doc.Totals.CacheReadTokens != 20 {
		t.Fatalf("totals = %+v", doc.Totals)
	}
}

func TestUpsertEventMovesSameModelBetweenProviderBuckets(t *testing.T) {
	root := t.TempDir()
	store := NewUsageFileStore(root)
	at := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	base := usageFileEvent{
		EventID: "replace", Kind: usageEventKindProvider, At: at,
		Provider: "openai", Model: "shared-model", InputTokens: 100, UsagePresent: true,
	}
	if err := store.UpsertEvent(base); err != nil {
		t.Fatalf("upsert base event: %v", err)
	}
	if err := store.UpsertEvent(usageFileEvent{
		EventID: "existing", Kind: usageEventKindProvider, At: at,
		Provider: "anthropic", Model: "shared-model", InputTokens: 40, UsagePresent: true,
	}); err != nil {
		t.Fatalf("upsert destination event: %v", err)
	}

	moved := base
	moved.Provider = " anthropic "
	moved.InputTokens = 150
	if err := store.UpsertEvent(moved); err != nil {
		t.Fatalf("replace event: %v", err)
	}

	doc := readDoc(t, filepath.Join(root, usageFileName))
	oldBucket, ok := providerModelBucket(doc.Models, "openai", "shared-model")
	if !ok || oldBucket.ProviderCalls != 0 || oldBucket.InputTokens != 0 || oldBucket.TotalTokens != 0 {
		t.Fatalf("old provider bucket was not reverted: %+v ok=%v", oldBucket, ok)
	}
	current, ok := providerModelBucket(doc.Models, "anthropic", "shared-model")
	if !ok || current.ProviderCalls != 2 || current.InputTokens != 190 || current.TotalTokens != 190 {
		t.Fatalf("new provider bucket = %+v ok=%v", current, ok)
	}
	if len(doc.Daily) != 1 {
		t.Fatalf("daily buckets = %+v", doc.Daily)
	}
	dailyOld, ok := providerModelBucket(doc.Daily[0].Models, "openai", "shared-model")
	if !ok || dailyOld.ProviderCalls != 0 || dailyOld.InputTokens != 0 {
		t.Fatalf("old daily provider bucket was not reverted: %+v ok=%v", dailyOld, ok)
	}
	dailyCurrent, ok := providerModelBucket(doc.Daily[0].Models, "anthropic", "shared-model")
	if !ok || dailyCurrent.ProviderCalls != 2 || dailyCurrent.InputTokens != 190 {
		t.Fatalf("new daily provider bucket = %+v ok=%v", dailyCurrent, ok)
	}
	if doc.Totals.ProviderCalls != 2 || doc.Totals.InputTokens != 190 {
		t.Fatalf("totals = %+v", doc.Totals)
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

func TestUpsertEventTracksKnownZeroAndUnknownCacheUsageSeparately(t *testing.T) {
	root := t.TempDir()
	store := NewUsageFileStore(root)
	at := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)

	if err := store.UpsertEvent(usageFileEvent{
		EventID: "known-zero", Kind: usageEventKindProvider, At: at,
		Model: "gpt-5.6", InputTokens: 100, UsagePresent: true,
		CacheReadPresent: true, CacheWritePresent: true,
	}); err != nil {
		t.Fatalf("upsert known-zero: %v", err)
	}
	if err := store.UpsertEvent(usageFileEvent{
		EventID: "unknown", Kind: usageEventKindProvider, At: at,
		Model: "compatible", InputTokens: 50, UsagePresent: true,
	}); err != nil {
		t.Fatalf("upsert unknown: %v", err)
	}

	doc := readDoc(t, filepath.Join(root, usageFileName))
	if doc.SchemaVersion != 4 {
		t.Fatalf("schema version = %d", doc.SchemaVersion)
	}
	observation := doc.Totals.usageFileCacheObservation
	if observation.CacheReadObservedCalls != 1 || observation.CacheReadUnknownCalls != 1 {
		t.Fatalf("read observation = %+v", observation)
	}
	if observation.CacheWriteObservedCalls != 1 || observation.CacheWriteUnknownCalls != 1 || observation.CacheCompleteObservedCalls != 1 {
		t.Fatalf("write observation = %+v", observation)
	}
	if observation.ObservedInputTokens != 100 || observation.ObservedCacheReadTokens != 0 || observation.UnknownPromptTokens != 50 {
		t.Fatalf("observed tokens = %+v", observation)
	}
}

func TestReadUsageFileMigratesLegacyCountersWithoutInventingPresence(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, usageFileName)
	legacy := `{
		"schema_version": 3,
		"totals": {"provider_calls": 1, "input_tokens": 10, "cache_read_tokens": 90, "total_tokens": 100},
		"models": [{"model": "legacy", "provider_calls": 1, "input_tokens": 10, "cache_read_tokens": 90, "total_tokens": 100}],
		"daily": [{"date": "2026-08-14", "provider_calls": 1, "input_tokens": 10, "cache_read_tokens": 90, "total_tokens": 100}],
		"recent_events": [{"event_id": "legacy", "kind": "provider_call", "at": "2026-08-14T10:00:00Z", "input_tokens": 10, "cache_read_tokens": 90, "total_tokens": 100, "usage_present": true}]
	}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy usage: %v", err)
	}

	doc, err := readUsageFileDocument(path)
	if err != nil {
		t.Fatalf("read migrated usage: %v", err)
	}
	if doc.SchemaVersion != 4 || doc.Totals.LegacyUnknownCalls != 1 || doc.Totals.LegacyUnknownPromptTokens != 100 {
		t.Fatalf("migrated totals = %+v", doc.Totals)
	}
	if doc.Totals.CacheReadObservedCalls != 0 || doc.Totals.CacheReadUnknownCalls != 1 {
		t.Fatalf("legacy presence was invented: %+v", doc.Totals.usageFileCacheObservation)
	}
	if len(doc.RecentEvents) != 1 || !doc.RecentEvents[0].LegacyUnknown || doc.RecentEvents[0].CacheReadPresent {
		t.Fatalf("migrated events = %+v", doc.RecentEvents)
	}

	store := NewUsageFileStore(root)
	if err := store.UpsertEvent(usageFileEvent{
		EventID: "new", Kind: usageEventKindProvider, At: time.Date(2026, 8, 14, 11, 0, 0, 0, time.UTC),
		InputTokens: 25, CacheReadPresent: true, CacheWritePresent: true, UsagePresent: true,
	}); err != nil {
		t.Fatalf("upsert after migration: %v", err)
	}
	persisted := readDoc(t, path)
	if persisted.SchemaVersion != 4 || persisted.Totals.ProviderCalls != 2 {
		t.Fatalf("persisted migrated totals = %+v", persisted.Totals)
	}
	if persisted.Totals.LegacyUnknownCalls != 1 || persisted.Totals.CacheReadObservedCalls != 1 {
		t.Fatalf("legacy/new observations were mixed: %+v", persisted.Totals.usageFileCacheObservation)
	}
}

func TestReadUsageFileRebuildsMigratedLegacyEventIndex(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, usageFileName)
	legacy := `{
		"schema_version": 3,
		"totals": {"provider_calls": 1, "input_tokens": 10, "total_tokens": 10},
		"recent_events": [{"event_id": "legacy", "kind": "provider_call", "at": "2026-08-14T10:00:00Z", "input_tokens": 10, "total_tokens": 10, "usage_present": true}],
		"event_index": {"legacy": {"event_id": "legacy", "kind": "provider_call", "at": "2026-08-14T10:00:00Z", "input_tokens": 10, "total_tokens": 10, "usage_present": true, "cache_read_present": true}}
	}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy usage: %v", err)
	}

	doc, err := readUsageFileDocument(path)
	if err != nil {
		t.Fatalf("read migrated usage: %v", err)
	}
	indexed, ok := doc.EventIndex["legacy"]
	if !ok || !indexed.LegacyUnknown || indexed.CacheReadPresent || indexed.CacheWritePresent {
		t.Fatalf("migrated index retained stale presence: %#v", doc.EventIndex)
	}
}

func TestUpsertEventPersistsCacheDiagnostics(t *testing.T) {
	root := t.TempDir()
	store := NewUsageFileStore(root)
	if err := store.UpsertEvent(usageFileEvent{
		EventID: "diagnostic", Kind: usageEventKindProvider, At: time.Now(),
		Model: "gpt-5.6", Provider: "openai", InputTokens: 10,
		CacheReadPresent: true, CacheWritePresent: true,
		ResolvedChannelID: "channel", ResolvedModelID: "gpt-5.6-final",
		Endpoint: "/v1/responses", RequestPath: "/v1/responses",
		CacheDomainID: "domain", CacheRouteID: "route", CachePolicy: "hybrid", CanonicalBodyHash: "body",
		StableFrontierHash: "frontier", StableFrontierPath: "input[0].content[0]",
		BreakpointCount: 2, ExpectedCacheRead: true, PreviousFrontierMatched: true,
	}); err != nil {
		t.Fatalf("upsert diagnostic: %v", err)
	}
	doc := readDoc(t, filepath.Join(root, usageFileName))
	if len(doc.RecentEvents) != 1 {
		t.Fatalf("recent events = %+v", doc.RecentEvents)
	}
	event := doc.RecentEvents[0]
	if event.ResolvedModelID != "gpt-5.6-final" || event.CacheDomainID != "domain" || event.CacheRouteID != "route" || event.CachePolicy != "hybrid" || event.StableFrontierHash != "frontier" || !event.ExpectedCacheRead {
		t.Fatalf("diagnostic event = %+v", event)
	}
}
