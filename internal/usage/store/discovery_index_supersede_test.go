package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestSupersededClaudeDiscoveryIndexRowsAreReclaimedOnOpen(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	insertDiscoveryIndexRow(t, first.db, "claude-code", "claude-discovery-v1", "/legacy.jsonl")
	insertDiscoveryIndexRow(t, first.db, "claude-code", "claude-discovery-v2", "/current.jsonl")
	insertDiscoveryIndexRow(t, first.db, "codex", "codex-discovery-v1", "/rollout.jsonl")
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
