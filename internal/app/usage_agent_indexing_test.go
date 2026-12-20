package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/store"

	"cursor/internal/usage/usagetest"
)

func TestUsageAgentIngestDefersIndexingUntilDrain(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	ctx, database, adapters := productionUsageTest(t)
	at := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	content := []byte(`{"response":"production-index-sentinel"}`)
	artifact := usage.Artifact{ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
		MediaType: "application/json", SizeBytes: int64(len(content)), Content: content,
		CapturedAt: at, CaptureLevel: usage.CaptureLevelTransportFull}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "session", SourceID: usage.SourceCodex, NativeID: "session",
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at}},
		Requests: []usage.LogicalRequest{{ID: "request", SessionID: "session", SourceID: usage.SourceCodex,
			NativeID: "request", CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at}},
		Events: []usage.Event{{ID: "event", SessionID: "session", RequestID: "request", Type: "response",
			At: at, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}},
		Artifacts: []usage.Artifact{artifact}}
	if err := adapters.ingest.Ingest(ctx, batch); err != nil {
		t.Fatal(err)
	}
	filter := usage.DashboardFilter{FromUTC: at.Add(-time.Hour), ToUTC: at.Add(time.Hour), Timezone: "UTC"}
	// 新契约:Ingest 只入队。全文索引曾在扫描关键路径上逐批执行(且与 ingest 抢同一把
	// 锁),现在由扫描收尾的 DrainSearchIndex 统一消费,搜索晚一步可用。
	early, err := database.Search(ctx, usage.SearchQuery{Filter: filter, Text: "production-index-sentinel", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(early.Items) != 0 {
		t.Fatal("ingest indexed synchronously; the scan hot path should only enqueue")
	}
	if err := adapters.ingest.DrainSearchIndex(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := database.Search(ctx, usage.SearchQuery{Filter: filter, Text: "production-index-sentinel", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) == 0 {
		t.Fatal("drained index still cannot find the artifact")
	}
	for _, item := range result.Items {
		if item.EntityType != "request" || item.EntityID != "request" {
			t.Fatalf("production search result leaked owner: %#v", result.Items)
		}
	}
}

func TestProductionUsageCollectorsPersistCodexRawAppend(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	path := filepath.Join(home, "sessions", "2026", "08", "12", "rollout-production.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	content := productionCodexRollout("production-append")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, database, adapters := productionUsageTest(t)
	source := codexProductionCollector(t, newUsageCollectors(database))
	coordinator := collector.NewCoordinator(adapters.ingest, source)
	if _, err := coordinator.Run(ctx, usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	appendix := productionCodexTurn("2026-08-12T12:01:00Z", 2, 1)
	appendUsageFixture(t, path, appendix)
	if _, err := coordinator.Run(ctx, usage.DefaultSettings()); err != nil {
		t.Fatalf("production Codex append failed: %v", err)
	}
	rootID := usage.ComputeArtifactID([]byte(content + appendix))
	segments, err := database.ArtifactSegments(ctx, rootID)
	if err != nil || len(segments) == 0 {
		t.Fatalf("production Codex append segments = %d, err=%v", len(segments), err)
	}
}

func TestProductionUsageCollectorsPersistClaudeRawAppend(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".claude", "projects", "p", "production-claude.jsonl")
	content := `{"type":"user","timestamp":"2026-08-12T12:00:00Z","message":{"content":"prompt"}}` + "\n" +
		productionClaudeUsage("production-claude-first", 3)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, database, adapters := productionUsageTest(t)
	source := productionCollector(t, newUsageCollectors(database), usage.SourceClaude)
	coordinator := collector.NewCoordinator(adapters.ingest, source)
	if _, err := coordinator.Run(ctx, usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	appendix := productionClaudeUsage("production-claude-next", 5)
	appendUsageFixture(t, path, appendix)
	if _, err := coordinator.Run(ctx, usage.DefaultSettings()); err != nil {
		t.Fatalf("production Claude append failed: %v", err)
	}
	want := []byte(content + appendix)
	rootID := usage.ComputeArtifactID(want)
	stream, found, err := database.ActiveRawStream(ctx, stableClaudeObservation("production-claude"))
	if err != nil || !found || stream.ActiveRootID != rootID || stream.ActiveGeneration != 1 {
		t.Fatalf("production Claude stream = %#v/%t/%v", stream, found, err)
	}
	assertStoredArtifact(t, database, storedArtifactExpectation{id: rootID, content: want})
}

func productionUsageTest(t *testing.T) (context.Context, *store.Store, usageAgentAdapters) {
	t.Helper()
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	adapters, err := buildUsageAgentAdapters(database, store.NewBlobStore())
	if err != nil {
		t.Fatal(err)
	}
	return ctx, database, adapters
}

func appendUsageFixture(t *testing.T, path, content string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteString(content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		t.Fatal(err)
	}
}

type storedArtifactExpectation struct {
	id      string
	content []byte
}

func assertStoredArtifact(t *testing.T, database *store.Store, expected storedArtifactExpectation) {
	t.Helper()
	reader, err := database.OpenArtifact(context.Background(), expected.id)
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	if err := errors.Join(readErr, reader.Close()); err != nil || string(got) != string(expected.content) {
		t.Fatalf("production Claude raw bytes = %d/%d, err=%v", len(got), len(expected.content), err)
	}
}

func codexProductionCollector(t *testing.T, sources []collector.Collector) collector.Collector {
	return productionCollector(t, sources, usage.SourceCodex)
}

func productionCollector(t *testing.T, sources []collector.Collector, sourceID string) collector.Collector {
	t.Helper()
	for _, source := range sources {
		if source.ID() == sourceID {
			return source
		}
	}
	t.Fatalf("production %s collector missing", sourceID)
	return nil
}

func productionClaudeUsage(id string, input int) string {
	return `{"type":"assistant","timestamp":"2026-08-12T12:00:01Z","uuid":"` + id +
		`","message":{"model":"claude-test","usage":{"input_tokens":` + intString(input) +
		`,"output_tokens":1}}}` + "\n"
}

func stableClaudeObservation(sessionID string) string {
	return stableTestID("observation", usage.SourceClaude, "session",
		usage.CanonicalSessionID(usage.SourceClaude, sessionID), "raw_jsonl")
}

func stableTestID(parts ...string) string {
	digest := sha256.New()
	for _, part := range parts {
		_, _ = digest.Write([]byte(part))
		_, _ = digest.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil))
}

func productionCodexRollout(id string) string {
	return `{"timestamp":"2026-08-12T12:00:00Z","type":"session_meta","payload":{"id":"` + id +
		`","timestamp":"2026-08-12T12:00:00Z","cwd":"/workspace/test"}}` + "\n" +
		productionCodexTurn("2026-08-12T12:00:01Z", 10, 2)
}

func productionCodexTurn(at string, input, output int) string {
	return `{"timestamp":"` + at + `","type":"turn_context","payload":{"model":"gpt-5.6"}}` + "\n" +
		`{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"token_count","info":` +
		`{"total_token_usage":{"input_tokens":` + intString(input) + `,"output_tokens":` + intString(output) +
		`},"last_token_usage":{"input_tokens":` + intString(input) + `,"output_tokens":` + intString(output) +
		`},"model":"gpt-5.6"}}}` + "\n"
}

func intString(value int) string { return strconv.Itoa(value) }
