package store

import (
	"context"
	"testing"

	"cursor/internal/usage/collector"
)

// 真机复现:每次 Discover 都调 Prune,而 Prune 无条件重建整 scope 的 winners
// 投影(30 万行级、每周期 2 次)——零变化的扫描也要付秒级到十秒级的重建成本。
// 契约:两条 DELETE 都没删到行时,跳过投影重建与代际 GC。
func TestNoopPruneSkipsWinnersRebuild(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	scope := collector.DiscoveryIndexScope{SourceID: "codex", IndexVersion: "index-v1", ParserVersion: "parser-v1"}
	entryA := testDiscoveryEntry("/history/a.jsonl", "token-a", `{"nativeId":"a"}`)
	entryB := testDiscoveryEntry("/history/b.jsonl", "token-b", `{"nativeId":"b"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entryA, entryB}); err != nil {
		t.Fatal(err)
	}
	insertWinnerMarker(t, db, scope)

	// keep 全部路径(含标记行自己的)→ 零删除 → 不应触发重建,标记行存活。
	if err := repository.Prune(context.Background(), scope,
		[]string{entryA.Metadata.Path, entryB.Metadata.Path, "/history/marker.jsonl"}); err != nil {
		t.Fatal(err)
	}
	if count := countWinnerMarkers(t, db); count != 1 {
		t.Fatalf("no-op prune 后标记行 = %d,重建不该发生", count)
	}

	// 真的删掉一个路径 → 必须重建,标记行被投影重算清掉。
	if err := repository.Prune(context.Background(), scope, []string{entryA.Metadata.Path}); err != nil {
		t.Fatal(err)
	}
	if count := countWinnerMarkers(t, db); count != 0 {
		t.Fatalf("有删除的 prune 后标记行 = %d,重建被错误跳过", count)
	}
}

// insertWinnerMarker 直插一行 winners 作为「重建是否发生」的观察哨:
// 重建 = DELETE 整 scope winners 后按活跃代际重算,合成行必然消失。
func insertWinnerMarker(t *testing.T, db *Store, scope collector.DiscoveryIndexScope) {
	t.Helper()
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO discovery_scopes(source_id,index_version,parser_version) VALUES(?,?,?)
			ON CONFLICT DO NOTHING`, []any{scope.SourceID, scope.IndexVersion, scope.ParserVersion}},
		{`INSERT OR IGNORE INTO discovery_scope_paths(path) VALUES('/history/marker.jsonl')`, nil},
		{`INSERT INTO discovery_record_generations(generation_id,source_id,index_version,parser_version,
			path,file_id,size_bytes,modified_at,change_token,state,created_at)
			VALUES('gen-marker',?,?,?,'/history/marker.jsonl','file:marker',1,0,'token-marker','complete',0)`,
			[]any{scope.SourceID, scope.IndexVersion, scope.ParserVersion}},
		{`INSERT INTO discovery_active_generations(source_id,index_version,parser_version,path,generation_id)
			VALUES(?,?,?,'/history/marker.jsonl','gen-marker')`,
			[]any{scope.SourceID, scope.IndexVersion, scope.ParserVersion}},
		{`INSERT INTO discovery_winners(scope_id,record_key,generation_id,path_id,line_number,end_offset,score)
			SELECT scopes.scope_id,'__marker__','gen-marker',paths.path_id,1,1,1
			FROM discovery_scopes scopes, discovery_scope_paths paths
			WHERE scopes.source_id=? AND scopes.index_version=? AND scopes.parser_version=?
				AND paths.path='/history/marker.jsonl'`,
			[]any{scope.SourceID, scope.IndexVersion, scope.ParserVersion}},
	}
	for _, statement := range statements {
		if _, err := db.db.Exec(statement.query, statement.args...); err != nil {
			t.Fatalf("insert winner marker: %v", err)
		}
	}
}

// 批量指纹必须与逐文件指纹逐字节一致——跳过判定两条路径混用,分歧即全量重扫。
func TestWinnerDigestsMatchPerFileWinnerDigest(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	scope := collector.DiscoveryIndexScope{SourceID: "codex", IndexVersion: "index-v1", ParserVersion: "parser-v1"}
	insertWinnerMarker(t, db, scope)

	bulk, err := repository.WinnerDigests(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	const markerPath = "/history/marker.jsonl"
	single, err := repository.WinnerDigest(context.Background(), collector.DiscoveryWinnerQuery{
		DiscoveryIndexScope: scope, Path: markerPath, EndOffset: 0, Limit: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	if bulk[markerPath] != single || single == "" {
		t.Fatalf("bulk=%q single=%q, 两条路径的指纹必须一致", bulk[markerPath], single)
	}
	if _, found := bulk["/history/absent.jsonl"]; found {
		t.Fatal("无 winner 行的路径不应出现在批量结果里")
	}
}

func countWinnerMarkers(t *testing.T, db *Store) int {
	t.Helper()
	var count int
	if err := db.db.QueryRow(
		`SELECT COUNT(*) FROM discovery_winners WHERE record_key='__marker__'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}
