package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 迁移文件每次开库都重放:ADD COLUMN 若不判存在,第二次开库就报 duplicate column。
func TestCostSourceMigrationIsIdempotentAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "usage.db")
	for round := range 3 {
		db, err := Open(context.Background(), path)
		if err != nil {
			t.Fatalf("open round %d: %v", round, err)
		}
		db.AwaitStartupMaintenance()
		assertColumns(t, db.db, "network_attempts", "cost_source")
		if !hasIndexPrefix(t, db.db, "network_attempts", []string{"cost_source", "id"}) {
			t.Fatalf("round %d: network_attempts has no cost_source index", round)
		}
		if got := rowCount(t, db, "cost_source_backfill_done"); got != 1 {
			t.Fatalf("round %d: backfill marker rows = %d, want 1", round, got)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// 旧库升级:迁移前已定价的行一次性标为精选价,未定价的保持空来源;
// 回填只做一次,之后写入的空来源行不会在下次开库时被改掉。
func TestCostSourceMigrationBackfillsPricedRowsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "usage.db")
	db := openPathForTest(t, path)
	start := latencyFilter().FromUTC
	requests, attempts := appendLatencyFact(nil, nil, latencyFact{"priced", start.Add(5 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, 30})
	requests, attempts = appendLatencyFact(requests, attempts, latencyFact{"unpriced", start.Add(6 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, 0})
	attempts[1].CostMicroUSD, attempts[1].CostCovered = nil, false
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	downgradeToPreCostSource(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db = openPathForTest(t, path)
	assertCostSource(t, db, "attempt-priced", "catalog")
	assertCostSource(t, db, "attempt-unpriced", "")
	if _, err := db.db.Exec(`UPDATE network_attempts SET cost_source='' WHERE id='attempt-priced'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openPathForTest(t, path)
	assertCostSource(t, db, "attempt-priced", "")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func openPathForTest(t *testing.T, path string) *Store {
	t.Helper()
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	return db
}

// downgradeToPreCostSource 把库还原成 015 之前的形态:没有 cost_source 列与回填标记。
func downgradeToPreCostSource(t *testing.T, db *Store) {
	t.Helper()
	for _, statement := range []string{
		`DROP INDEX network_attempts_cost_source_idx`,
		`ALTER TABLE network_attempts DROP COLUMN cost_source`,
		`DROP TABLE cost_source_backfill_done`,
	} {
		if _, err := db.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func assertCostSource(t *testing.T, db *Store, attemptID, want string) {
	t.Helper()
	var got string
	if err := db.db.QueryRow(`SELECT cost_source FROM network_attempts WHERE id=?`, attemptID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s cost_source = %q, want %q", attemptID, got, want)
	}
}
