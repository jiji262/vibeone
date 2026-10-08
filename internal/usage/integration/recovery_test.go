package integration_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	claudecollector "cursor/internal/usage/collector/claude"
	codexcollector "cursor/internal/usage/collector/codex"
	"cursor/internal/usage/store"

	_ "modernc.org/sqlite"

	"cursor/internal/usage/usagetest"
)

func TestRecoverySkipsUnchangedAppendAndKeepsPartialTailCheckpoint(t *testing.T) {
	usagetest.WithRawEvidence(t)
	corpus := materializeFrozenCorpus(t)
	settings, sources := corpusSources(t, corpus)
	database, databasePath := openIntegrationStore(t)
	first := runCollection(t, database, settings, sources...)
	if imports(first) == 0 || tableCount(t, databasePath, "sessions") != 9 {
		t.Fatal("initial frozen import did not persist all sessions")
	}
	beforeSessions := tableCount(t, databasePath, "sessions")
	beforeRequests := tableCount(t, databasePath, "logical_requests")
	beforeOffset := checkpointOffset(t, database, usage.SourceClaude, "session-main")
	_, sources = corpusSources(t, corpus)
	second := runCollection(t, database, settings, sources...)
	if imports(second) != 0 || tableCount(t, databasePath, "sessions") != beforeSessions {
		t.Fatal("unchanged files were parsed into new facts")
	}

	main := filepath.Join(corpus.ClaudeRoots[0], "projects", "fixture", "session-main.jsonl")
	appendFixtureLine(t, main, `{"type":"assistant","timestamp":"2026-08-10T01:00:00Z","uuid":"append-one","message":{"model":"claude-test","usage":{"input_tokens":3,"output_tokens":2}}}`+"\n")
	_, sources = corpusSources(t, corpus)
	runCollection(t, database, settings, sources...)
	if got := tableCount(t, databasePath, "logical_requests"); got != beforeRequests+1 {
		t.Fatalf("complete append requests = %d, want %d", got, beforeRequests+1)
	}
	completeOffset := checkpointOffset(t, database, usage.SourceClaude, "session-main")
	if completeOffset <= beforeOffset {
		t.Fatal("complete append did not advance the collector checkpoint")
	}

	appendFixtureLine(t, main, `{"type":"assistant","timestamp":"2026-08-10T01:00:01Z"`)
	_, sources = corpusSources(t, corpus)
	reports := runCollection(t, database, settings, sources...)
	if !hasStatus(reports, usage.CollectStatusPartial) {
		t.Fatal("incomplete JSONL tail must be reported as partial")
	}
	if got := checkpointOffset(t, database, usage.SourceClaude, "session-main"); got != completeOffset {
		t.Fatalf("partial tail advanced checkpoint to %d, want %d", got, completeOffset)
	}

	appendFixtureLine(t, main, `,"uuid":"append-two","message":{"model":"claude-test","usage":{"input_tokens":4,"output_tokens":1}}}`+"\n")
	_, sources = corpusSources(t, corpus)
	runCollection(t, database, settings, sources...)
	if got := tableCount(t, databasePath, "logical_requests"); got != beforeRequests+2 {
		t.Fatalf("completed partial tail requests = %d, want %d", got, beforeRequests+2)
	}
	if got := checkpointOffset(t, database, usage.SourceClaude, "session-main"); got <= completeOffset {
		t.Fatalf("completed partial tail did not advance checkpoint: %d <= %d", got, completeOffset)
	}
}

func TestDBFailpointRollsBackFactsCursorAndCAS(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := appdata.UsageDatabasePath()
	database, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	// 生产路径的 Open 会在后台写对账标记、跑 CAS 对账;旁路连接没有 busy_timeout,
	// 与它重叠就是 SQLITE_BUSY。先等它结束,测试才拿到静止的库。
	database.AwaitStartupMaintenance()
	artifact := crashArtifact([]byte("CAS is cleaned after DB abort"))
	batch := crashBatch()
	batch.Artifacts = []usage.Artifact{artifact}
	installDBAbortFailpoint(t, path)
	if err := database.Ingest(context.Background(), batch); err == nil {
		t.Fatal("DB failpoint accepted ingest")
	}
	if reader, err := store.NewBlobStore().Open(context.Background(), artifact.ID); err == nil {
		_ = reader.Close()
		t.Fatal("DB failpoint left a published CAS orphan")
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	database, err = store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	database.AwaitStartupMaintenance()
	if got := tableCount(t, path, "sessions"); got != 0 {
		t.Fatalf("DB failpoint left %d session facts", got)
	}
	if got := tableCount(t, path, "artifacts"); got != 0 {
		t.Fatalf("DB failpoint left %d artifact rows", got)
	}
	if _, found, err := database.LoadCheckpoint(context.Background(), usage.SourceCodex, "crash"); err != nil || found {
		t.Fatalf("DB failpoint advanced checkpoint: found=%v err=%v", found, err)
	}
	recoveryDB := openReadOnlySQLite(t, path)
	report, err := store.NewBlobStore().Reconcile(context.Background(), recoveryDB)
	closeErr := recoveryDB.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("reconcile CAS after DB abort: %v %v", err, closeErr)
	}
	if containsID(report.OrphanBlobIDs, artifact.ID) || containsID(report.GarbageCollectedIDs, artifact.ID) {
		t.Fatalf("normal rollback deferred CAS cleanup to reconcile: %+v", report)
	}
	if _, err := store.NewBlobStore().Open(context.Background(), artifact.ID); err == nil {
		t.Fatal("rollback CAS became readable after reconcile")
	}
}

func corpusSources(t *testing.T, corpus frozenCorpus) (usage.Settings, []collector.Collector) {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = append([]string(nil), corpus.ClaudeRoots...)
	settings.Sources.Codex.Roots = append([]string(nil), corpus.CodexRoots...)
	t.Setenv("CODEX_HOME", filepath.Join(corpus.Root, "empty-codex-home"))
	claude := claudecollector.New(claudecollector.Options{
		HomeDir: filepath.Join(corpus.Root, "empty-home"), Env: map[string]string{},
		DesktopDataDirs: []string{}, Now: func() time.Time { return time.Unix(100, 0).UTC() },
	})
	return settings, []collector.Collector{claude, codexcollector.New()}
}

func runCollection(t *testing.T, database *store.Store, settings usage.Settings, sources ...collector.Collector) []usage.CollectReport {
	t.Helper()
	reports, err := collector.NewCoordinator(database, sources...).Run(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	return reports
}

func openIntegrationStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage", "usage.db")
	database, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database, path
}

func appendFixtureLine(t *testing.T, path, line string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(line); err != nil {
		t.Fatal(err)
	}
}

func imports(reports []usage.CollectReport) int {
	result := 0
	for _, report := range reports {
		result += report.Imported
	}
	return result
}

func hasStatus(reports []usage.CollectReport, want usage.CollectStatus) bool {
	for _, report := range reports {
		if report.Status == want {
			return true
		}
	}
	return false
}

func checkpointOffset(t *testing.T, database *store.Store, source, scope string) int64 {
	t.Helper()
	checkpoint, found, err := database.LoadCheckpoint(context.Background(), source, scope)
	if err != nil || !found {
		t.Fatalf("checkpoint %s/%s: found=%v err=%v", source, scope, found, err)
	}
	return checkpoint.Offset
}

func tableCount(t *testing.T, path, table string) int {
	t.Helper()
	if table != "sessions" && table != "logical_requests" && table != "artifacts" {
		t.Fatalf("unexpected integration table %q", table)
	}
	database := openReadOnlySQLite(t, path)
	defer database.Close()
	var count int
	if err := database.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func executeSQL(path, statement string) error {
	database, err := openSQLite(path)
	if err != nil {
		return err
	}
	defer database.Close()
	_, err = database.Exec(statement)
	return err
}

func openReadOnlySQLite(t *testing.T, path string) *sql.DB {
	t.Helper()
	database, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	return database
}

func openSQLite(path string) (*sql.DB, error) {
	uri := &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	query := uri.Query()
	query.Set("mode", "rw")
	uri.RawQuery = query.Encode()
	return sql.Open("sqlite", uri.String())
}

func crashBatch() usage.IngestBatch {
	at := time.Unix(200, 0).UTC()
	return usage.IngestBatch{
		Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{
			ID: "crash-session", SourceID: usage.SourceCodex, NativeID: "crash", Status: "completed",
			CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at,
		}},
		Checkpoint: &usage.CollectorCheckpoint{
			CollectorID: usage.SourceCodex, Scope: "crash", Cursor: "after-failpoint", UpdatedAt: at,
		},
	}
}

func installDBAbortFailpoint(t *testing.T, path string) {
	t.Helper()
	const failpoint = `CREATE TRIGGER integration_abort_usage_event
		BEFORE INSERT ON usage_event_journal
		BEGIN SELECT RAISE(ABORT, 'integration DB failpoint'); END`
	if err := executeSQL(path, failpoint); err != nil {
		t.Fatalf("install DB failpoint: %v", err)
	}
}

func crashArtifact(content []byte) usage.Artifact {
	return usage.Artifact{
		ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex, SizeBytes: int64(len(content)),
		CapturedAt: time.Unix(200, 0).UTC(), CaptureLevel: usage.CaptureLevelTransportFull, Content: content,
	}
}

func containsID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
