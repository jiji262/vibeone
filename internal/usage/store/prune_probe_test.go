package store

import (
	"context"
	"os"
	"testing"
	"time"
)

// Manual probe: 在真机库副本上彩排 facts-only 清理(011 迁移 + 条件 VACUUM)。
// 用法: CURSORHUB_PROBE_PRUNE_DB=/tmp/dbsnap/fresh.db go test -run TestProbePruneRealCopy -v -timeout 30m
// 探针会真实修改目标文件——只能指向副本。
func TestProbePruneRealCopy(t *testing.T) {
	path := os.Getenv("CURSORHUB_PROBE_PRUNE_DB")
	if path == "" {
		t.Skip("set CURSORHUB_PROBE_PRUNE_DB=<copy path> to rehearse the prune")
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	opened := time.Since(started)
	var marker, artifacts, searchDocs int
	row := store.db.QueryRow(`SELECT (SELECT COUNT(*) FROM facts_only_prune_done),
		(SELECT COUNT(*) FROM artifacts), (SELECT COUNT(*) FROM search_origin_documents)`)
	if err := row.Scan(&marker, &artifacts, &searchDocs); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("open+migrate+vacuum took %s; size %dMB -> %dMB; marker=%d artifacts=%d searchDocs=%d",
		opened, before.Size()/1048576, after.Size()/1048576, marker, artifacts, searchDocs)
	if marker != 1 || artifacts != 0 || searchDocs != 0 {
		t.Fatalf("prune incomplete: marker=%d artifacts=%d searchDocs=%d", marker, artifacts, searchDocs)
	}
}
