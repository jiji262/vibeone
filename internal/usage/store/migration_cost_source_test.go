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
		// 不给 cost_source 建全表索引:真机 54 万行上建索引要多阻塞 6~7 秒。
		if hasIndexPrefix(t, db.db, "network_attempts", []string{"cost_source"}) {
			t.Fatalf("round %d: migration built a full-table cost_source index", round)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// 旧库升级不回填:迁移前已定价的行保持空来源,只有社区价行才写 litellm。
// 回填要改写全部已定价行并逐行触发搜索文档触发器,真机 54 万行的库上让 Open 多阻塞 20~50 秒,
// 首个查询必超时;而读侧只认 cost_source='litellm',空来源与 catalog 对所有查询等价。
func TestCostSourceMigrationLeavesExistingRowsUntouched(t *testing.T) {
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
	assertCostSource(t, db, "attempt-priced", "")
	assertCostSource(t, db, "attempt-unpriced", "")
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

// downgradeToPreCostSource 把库还原成 015 之前的形态:没有 cost_source 列与索引。
func downgradeToPreCostSource(t *testing.T, db *Store) {
	t.Helper()
	for _, statement := range []string{
		`DROP INDEX IF EXISTS network_attempts_cost_source_idx`,
		`ALTER TABLE network_attempts DROP COLUMN cost_source`,
		// 早期开发版建过一次性回填标记表;删掉它,旧库形态才不会碰巧让回填被跳过。
		`DROP TABLE IF EXISTS cost_source_backfill_done`,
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
