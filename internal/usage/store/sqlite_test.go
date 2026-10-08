package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"cursor/internal/appdata"
)

func TestOpenConfiguresSQLite(t *testing.T) {
	store := openTestStore(t)
	want := map[string]int{"foreign_keys": 1, "busy_timeout": 5000, "synchronous": 1}
	for pragma, expected := range want {
		var actual int
		if err := store.db.QueryRow("PRAGMA " + pragma).Scan(&actual); err != nil {
			t.Fatalf("read %s: %v", pragma, err)
		}
		if actual != expected {
			t.Errorf("%s = %d, want %d", pragma, actual, expected)
		}
	}
	var journalMode string
	if err := store.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
}

func TestOpenAtProductionUsagePath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if got, want := store.path, canonicalDatabasePath(appdata.UsageDatabasePath()); got != want {
		t.Fatalf("database path = %q, want %q", got, want)
	}
}

func TestOpenCreatesCompleteInitialSchema(t *testing.T) {
	store := openTestStore(t)
	want := []string{
		"sessions", "session_edges", "logical_requests", "network_attempts",
		"events", "observations", "artifacts", "artifact_refs", "usage_buckets",
		"bucket_cache_timezones", "legacy_usage_daily", "collector_cursors",
		"scan_runs", "data_gaps", "collector_health", "tombstones",
		"pricing_snapshots", "price_entries", "model_aliases", "settings",
		"bridge_events", "producer_state", "usage_event_journal",
	}
	for _, table := range want {
		if !tableExists(t, store.db, table) {
			t.Errorf("missing table %s", table)
		}
	}
	assertColumns(t, store.db, "sessions", "device_id", "terminal_id", "capture_level")
	assertColumns(t, store.db, "logical_requests", "device_id", "terminal_id", "capture_level")
}

func TestOpenCreatesFilterAndForeignKeyIndexes(t *testing.T) {
	store := openTestStore(t)
	checks := map[string][]string{
		"sessions":          {"source_tool", "model", "project", "terminal", "capture_level", "occurred_at"},
		"logical_requests":  {"session_id", "started_at"},
		"network_attempts":  {"request_id", "started_at"},
		"events":            {"artifact_id"},
		"observations":      {"subject_id", "source_tool", "observed_at"},
		"usage_buckets":     {"timezone", "aggregation_version", "bucket_start_utc"},
		"collector_cursors": {"source_tool", "updated_at"},
		"data_gaps":         {"source_tool", "from_utc"},
	}
	for table, prefix := range checks {
		if !hasIndexPrefix(t, store.db, table, prefix) {
			t.Errorf("%s has no index prefix %v", table, prefix)
		}
	}
	if !hasIndexPrefix(t, store.db, "sessions", []string{"source_tool", "native_id", "started_at"}) {
		t.Error("sessions has no native/time index")
	}
	if !hasIndexPrefix(t, store.db, "network_attempts", []string{"pricing_snapshot_id"}) {
		t.Error("network_attempts has no pricing snapshot index")
	}
}

func TestOpenRejectsUnknownCaptureLevel(t *testing.T) {
	store := openTestStore(t)
	_, err := store.db.Exec(`INSERT INTO artifacts
		(id, canonical_id, content_hash, source_tool, captured_at, capture_level)
		VALUES ('a', 'a', 'a', 'codex', 1, 'unknown')`)
	if err == nil {
		t.Fatal("invalid capture level was accepted")
	}
}

func TestConcurrentReaders(t *testing.T) {
	store := openTestStore(t)
	const readers = 8
	var wait sync.WaitGroup
	errors := make(chan error, readers)
	for range readers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for range 50 {
				var count int
				if err := store.db.QueryRowContext(context.Background(), "SELECT count(*) FROM sessions").Scan(&count); err != nil {
					errors <- err
					return
				}
			}
		}()
	}
	wait.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "usage.db")
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// Open 在后台跑启动维护：它会读删除维护标记，有标记就重建并按版本清掉。
	// 负载高时它晚于测试写标记才执行，会替测试把标记清掉；先等它结束，测试才拿到静止的库。
	store.AwaitStartupMaintenance()
	return store
}

func tableExists(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var count int
	err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type='table' AND name=?", table).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	return count == 1
}

func assertColumns(t *testing.T, db *sql.DB, table string, want ...string) {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, kind string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	for _, column := range want {
		if !slices.Contains(columns, column) {
			t.Errorf("%s missing column %s", table, column)
		}
	}
}

func hasIndexPrefix(t *testing.T, db *sql.DB, table string, prefix []string) bool {
	t.Helper()
	rows, err := db.Query("PRAGMA index_list(" + table + ")")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	for _, name := range names {
		columns := indexColumns(t, db, name)
		if len(columns) >= len(prefix) && slices.Equal(columns[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

func indexColumns(t *testing.T, db *sql.DB, index string) []string {
	t.Helper()
	rows, err := db.Query("PRAGMA index_info(" + index + ")")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var seq, cid int
		var name string
		if err := rows.Scan(&seq, &cid, &name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	return columns
}
