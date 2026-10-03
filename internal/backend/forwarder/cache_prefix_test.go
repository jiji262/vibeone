package forwarder

import (
	"reflect"
	"strings"
	"testing"

	modeladapter "cursor/internal/backend/agent/model"
)

func TestTurnUsageSnapshotProjectionKeepsCacheDiagnostics(t *testing.T) {
	diagnostics := modeladapter.CacheDiagnostics{
		Provider: "openai", ResolvedChannelID: "channel", ResolvedModelID: "gpt-5.6",
		CacheRouteID: "route", CacheDomainID: "domain", StableFrontierHash: "frontier",
		ExpectedCacheRead: true, ActualCacheRead: true,
	}
	event := modeladapter.ModelEvent{
		Provider: "openai", Model: "gpt-5.6",
		InputTokens: 10, OutputTokens: 4, CacheReadTokens: 20, CacheWriteTokens: 3,
		UsagePresent: true, CacheReadPresent: true, CacheWritePresent: true,
		CacheDiagnostics: diagnostics,
	}
	snapshot := turnUsageSnapshotFromModelEvent(event)
	if snapshot.Provider != event.Provider || snapshot.Model != event.Model ||
		snapshot.InputTokens != event.InputTokens || snapshot.OutputTokens != event.OutputTokens ||
		snapshot.CacheReadTokens != event.CacheReadTokens || snapshot.CacheWriteTokens != event.CacheWriteTokens ||
		!snapshot.UsagePresent || !snapshot.CacheReadPresent || !snapshot.CacheWritePresent ||
		!reflect.DeepEqual(snapshot.CacheDiagnostics, diagnostics) {
		t.Fatalf("usage snapshot projection = %#v", snapshot)
	}
}

func TestGuardCompiledConversationTransformsStableSnapshotIdentically(t *testing.T) {
	longText := strings.Repeat("x", promptGuardCompiledMessageChars+100)
	compiled := CompiledConversation{
		Messages: []modeladapter.Message{
			{Role: "system", Content: "system"},
			{Role: "user", Content: longText, ContentParts: []modeladapter.ContentPart{{Type: "text", Text: longText}}},
			{Role: "user", Content: "dynamic"},
		},
		StableMessages: []modeladapter.Message{
			{Role: "system", Content: "system"},
			{Role: "user", Content: longText, ContentParts: []modeladapter.ContentPart{{Type: "text", Text: longText}}},
		},
	}

	guarded := guardCompiledConversationForProvider(compiled)
	if !reflect.DeepEqual(guarded.StableMessages, guarded.Messages[:len(guarded.StableMessages)]) {
		t.Fatalf("guarded stable snapshot is no longer a strict prefix:\nfull=%#v\nstable=%#v", guarded.Messages, guarded.StableMessages)
	}
	if guarded.Messages[1].Content == longText || guarded.Messages[1].ContentParts[0].Text == longText {
		t.Fatal("test fixture was not truncated by the provider guard")
	}
}

func TestEditErrorReplayDoesNotChangeWhenItBecomesHistorical(t *testing.T) {
	content := `{"error":{"error":"exact provider edit error","modelVisibleError":"re-read required"}}`
	projected := limitProjectedToolResultReplay("PatchEdit", content, "", false)
	if !strings.Contains(projected, "exact provider edit error") {
		t.Fatalf("edit error lost during canonical projection: %s", projected)
	}
	if strings.Contains(projected, "historical edit error omitted") {
		t.Fatalf("projection still applies a historical-only rewrite: %s", projected)
	}
	if replayed := limitProjectedToolResultReplay("PatchEdit", content, "", false); replayed != projected {
		t.Fatalf("same stored result projected differently:\nfirst=%s\nnext=%s", projected, replayed)
	}
}
