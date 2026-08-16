package app

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/store"

	"cursor/internal/usage/usagetest"
)

const productionDenseClaudeRequests = 65

func TestProductionUsageRestartReusesDiscoveryAndIndexesAppend(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, ".claude", "projects", "dense", "restart.jsonl")
	content := denseProductionClaudeHistory(productionDenseClaudeRequests)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(home, "usage.db")
	first := openProductionStoreAt(t, databasePath)
	runProductionCollector(t, first, usage.SourceClaude)
	beforeGenerations, beforeRequests := usageRestartCounts(t, databasePath)
	if beforeGenerations != 1 || beforeRequests != productionDenseClaudeRequests {
		t.Fatalf("initial generations/requests = %d/%d", beforeGenerations, beforeRequests)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := openProductionStoreAt(t, databasePath)
	defer second.Close()
	runProductionCollector(t, second, usage.SourceClaude)
	afterGenerations, afterRequests := usageRestartCounts(t, databasePath)
	if afterGenerations != beforeGenerations || afterRequests != beforeRequests {
		t.Fatalf("unchanged restart generations/requests = %d/%d, want %d/%d",
			afterGenerations, afterRequests, beforeGenerations, beforeRequests)
	}
	appendix := productionClaudeSearchUsage("restart-search-request", "restartsearchsentinel", 7)
	appendUsageFixture(t, path, appendix)
	// 与生产一致:每轮扫描(含 append 增量)结束都由收尾 drain 消费索引 job。
	runProductionCollector(t, second, usage.SourceClaude)
	assertProductionRestartResult(t, productionRestartExpectation{database: second, databasePath: databasePath,
		content: []byte(content + appendix), wantRequests: beforeRequests + 1})
}

func openProductionStoreAt(t *testing.T, path string) *store.Store {
	t.Helper()
	database, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return database
}

func runProductionCollector(t *testing.T, database *store.Store,
	sourceID string,
) *collector.Coordinator {
	t.Helper()
	adapters, err := buildUsageAgentAdapters(database, store.NewBlobStore())
	if err != nil {
		t.Fatal(err)
	}
	source := productionCollector(t, newUsageCollectors(database), sourceID)
	coordinator := collector.NewCoordinator(adapters.ingest, source)
	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	// 生产路径里由 Scanner 在扫描收尾统一消费索引 job;这里直接驱动 coordinator,
	// 需要手动补同一步。
	if err := adapters.ingest.DrainSearchIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	return coordinator
}

func usageRestartCounts(t *testing.T, path string) (int, int) {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var generations, requests int
	if err := database.QueryRow(`SELECT COUNT(*) FROM discovery_record_generations`).Scan(&generations); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM logical_requests`).Scan(&requests); err != nil {
		t.Fatal(err)
	}
	return generations, requests
}

type productionRestartExpectation struct {
	database     *store.Store
	databasePath string
	content      []byte
	wantRequests int
}

func assertProductionRestartResult(t *testing.T, expected productionRestartExpectation) {
	t.Helper()
	rootID := usage.ComputeArtifactID(expected.content)
	assertStoredArtifact(t, expected.database, storedArtifactExpectation{id: rootID, content: expected.content})
	_, requests := usageRestartCounts(t, expected.databasePath)
	if requests != expected.wantRequests {
		t.Fatalf("restart request rows = %d, want %d", requests, expected.wantRequests)
	}
	filter := usage.DashboardFilter{FromUTC: time.Date(2026, 8, 12, 0, 0, 0, 0, time.UTC),
		ToUTC: time.Date(2026, 8, 13, 0, 0, 0, 0, time.UTC), Timezone: "UTC"}
	result, err := expected.database.Search(context.Background(), usage.SearchQuery{
		Filter: filter, Text: "restartsearchsentinel", Limit: 20})
	if err != nil || len(result.Items) != 1 || result.Items[0].EntityType != "request" {
		t.Fatalf("restart append search = %#v, err=%v, state=%s", result.Items, err,
			usageRestartSearchState(t, expected.databasePath, stableTestID("request", "restart-search-request")))
	}
}

func usageRestartSearchState(t *testing.T, path, requestID string) string {
	t.Helper()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	const query = `SELECT
		(SELECT COUNT(*) FROM logical_requests WHERE id=?),
		(SELECT COUNT(*) FROM search_index_origins WHERE entity_id=?),
		(SELECT COUNT(*) FROM search_index_jobs j JOIN search_index_origins o ON o.id=j.origin_id WHERE o.entity_id=?),
		(SELECT COUNT(*) FROM search_origin_documents WHERE entity_id=?),
		COALESCE((SELECT substr(content,1,160) FROM search_origin_documents WHERE entity_id=? LIMIT 1),''),
		COALESCE((SELECT media_type||':'||start_offset||'-'||end_offset FROM search_index_origins
			WHERE entity_id=? LIMIT 1),'')`
	var requests, origins, jobs, documents int
	var sample, origin string
	err = database.QueryRow(query, requestID, requestID, requestID, requestID, requestID, requestID).
		Scan(&requests, &origins, &jobs, &documents, &sample, &origin)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("request=%d origins=%d jobs=%d documents=%d sample=%q origin=%q",
		requests, origins, jobs, documents, sample, origin)
}

func denseProductionClaudeHistory(count int) string {
	var content strings.Builder
	content.WriteString(`{"type":"user","timestamp":"2026-08-12T12:00:00Z","message":{"content":"prompt"}}`)
	content.WriteByte('\n')
	for index := 0; index < count; index++ {
		content.WriteString(productionClaudeUsage(fmt.Sprintf("dense-%05d", index), index%17+1))
	}
	return content.String()
}

func productionClaudeSearchUsage(id, content string, input int) string {
	return `{"type":"assistant","timestamp":"2026-08-12T12:01:00Z","uuid":"` + id +
		`","message":{"model":"claude-test","content":"` + content + `","usage":{"input_tokens":` +
		intString(input) + `,"output_tokens":1}}}` + "\n"
}
