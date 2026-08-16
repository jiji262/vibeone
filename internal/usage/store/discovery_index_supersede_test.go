package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 升级路径:标记未落库的老库,重开时清掉被取代的 claude-discovery-v1 行。
func TestSupersededClaudeDiscoveryIndexRowsAreReclaimedOnUpgrade(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	insertDiscoveryIndexRow(t, first.db, "claude-code", "claude-discovery-v1", "/legacy.jsonl")
	insertDiscoveryIndexRow(t, first.db, "claude-code", "claude-discovery-v2", "/current.jsonl")
	insertDiscoveryIndexRow(t, first.db, "codex", "codex-discovery-v1", "/rollout.jsonl")
	// 模拟「清理尚未执行过」的老库:去掉一次性标记。
	if _, err := first.db.Exec(`DELETE FROM discovery_v2_prune_done`); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if got := discoveryIndexVersions(t, second.db); got != "claude-discovery-v2,codex-discovery-v1" {
		t.Fatalf("retained discovery index versions = %q", got)
	}
}

// 回归守卫:006 的清理把当时的版本号写死,又每次开库重放——索引版本升到 v3 后
// 每次启动都会把刚写好的 v3 行删光,表现为 discovery 索引永远复用不了、
// 每个文件重新全量预检。清理必须是一次性的,新版本行要能跨重启存活。
func TestCurrentDiscoveryIndexRowsSurviveRepeatedOpens(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	insertDiscoveryIndexRow(t, first.db, "claude-code", "claude-discovery-v3", "/fresh.jsonl")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 2; round++ {
		reopened, err := Open(context.Background(), databasePath)
		if err != nil {
			t.Fatal(err)
		}
		got := discoveryIndexVersions(t, reopened.db)
		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
		if got != "claude-discovery-v3" {
			t.Fatalf("round %d retained versions = %q, want claude-discovery-v3", round, got)
		}
	}
}

func insertDiscoveryIndexRow(t *testing.T, database *sql.DB, sourceID, indexVersion, path string) {
	t.Helper()
	const query = `INSERT INTO discovery_index(source_id,index_version,parser_version,path,file_id,
		size_bytes,modified_at,change_token,payload,payload_checksum,updated_at)
		VALUES(?,?,'parser-v1',?,'file-id',1,1,'token',x'7b7d','sha256:0',1)`
	if _, err := database.Exec(query, sourceID, indexVersion, path); err != nil {
		t.Fatal(err)
	}
}

func discoveryIndexVersions(t *testing.T, database *sql.DB) string {
	t.Helper()
	rows, err := database.Query(`SELECT group_concat(index_version) FROM
		(SELECT DISTINCT index_version FROM discovery_index ORDER BY index_version)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var versions sql.NullString
	if rows.Next() {
		if err := rows.Scan(&versions); err != nil {
			t.Fatal(err)
		}
	}
	return versions.String
}
