package store

import (
	"context"
	"fmt"
	"testing"

	"cursor/internal/usage/collector"
)

func winnerColumnNames(t *testing.T, database *Store) map[string]string {
	t.Helper()
	rows, err := database.db.Query(`SELECT name,type FROM pragma_table_info('discovery_winners')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := make(map[string]string)
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			t.Fatal(err)
		}
		columns[name] = kind
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return columns
}

func commitAcrossPaths(t *testing.T, repository *DiscoveryIndexRepository, paths, keysPerPath int) {
	t.Helper()
	commits := make([]collector.DiscoveryRecordCommit, 0, paths)
	for pathIndex := 0; pathIndex < paths; pathIndex++ {
		path := fmt.Sprintf("/very/long/absolute/path/to/a/claude/session/file-%03d.jsonl", pathIndex)
		records := make([]collector.DiscoveryRecord, 0, keysPerPath)
		for key := 0; key < keysPerPath; key++ {
			records = append(records, discoveryRecord(int64(key),
				fmt.Sprintf("key-%03d-%03d", pathIndex, key), int64(100+key), int64(1+key), 5))
		}
		commits = append(commits, repository.stageDiscoveryRecords(t,
			discoveryRecordMetadata(path, fmt.Sprintf("token-%03d", pathIndex)), records))
	}
	commitDiscoveryRecords(t, repository, commits)
}

// 真机剖析: discovery_record_winners 在 28 个源文件上写了 296017 行, 每行完整存了
// source_id/index_version/parser_version 三个重复字符串 + 平均 155 字节的绝对路径,
// 而这套宽键还被主键和 path_idx 各复制一遍 —— 该表连同两个索引占了 188 MB (全库 46%),
// 按 5929 个文件外推是几十 GB 的纯重复写入。
// 宽键其实是两个独立维度: 主键用 (source_id,index_version,parser_version)(不含 path),
// path 只是「哪个文件胜出」的值。两者分别驻留成整数即可。
func TestDiscoveryWinnersInternTheWideKey(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	commitAcrossPaths(t, repository, 4, 3)

	columns := winnerColumnNames(t, database)
	for _, repeated := range []string{"source_id", "index_version", "parser_version", "path"} {
		if _, present := columns[repeated]; present {
			t.Fatalf("discovery_winners 仍逐行存 %q; 宽键必须驻留成整数", repeated)
		}
	}
	for _, interned := range []string{"scope_id", "path_id"} {
		if kind := columns[interned]; kind != "INTEGER" {
			t.Fatalf("column %q type = %q, want INTEGER", interned, kind)
		}
	}

	// 4 个路径 × 3 个 key = 12 条 winner, 但只该有 1 个 scope、4 条路径。
	if got := rowCount(t, database, "discovery_winners"); got != 12 {
		t.Fatalf("winners = %d, want 12", got)
	}
	if got := rowCount(t, database, "discovery_scopes"); got != 1 {
		t.Fatalf("interned scopes = %d, want 1", got)
	}
	if got := rowCount(t, database, "discovery_scope_paths"); got != 4 {
		t.Fatalf("interned paths = %d, want 4", got)
	}
}

// 驻留不能改变查询语义: 胜出者仍按 path 精确检索。
func TestDiscoveryWinnersStayQueryableAfterInterning(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/a.jsonl", "a"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "shared", 100, 1, 5)}),
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/b.jsonl", "b"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "shared", 200, 2, 9)}),
	})
	// 分数高的 /b.jsonl 胜出; /a.jsonl 这一页应为空。
	repository.requireDiscoveryWinner(t, "/b.jsonl", winnerAt("shared", 2, 9))
	rows, err := repository.LoadWinnerPage(context.Background(), collector.DiscoveryWinnerQuery{
		DiscoveryIndexScope: discoveryRecordMetadata("/a.jsonl", "probe").Scope(),
		Path:                "/a.jsonl", Limit: collector.MaxDiscoveryWinnerPage,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("losing path returned %d winners, want 0", len(rows))
	}
}
