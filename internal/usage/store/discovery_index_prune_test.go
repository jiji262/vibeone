package store

import (
	"context"
	"testing"

	"cursor/internal/usage/collector"
)

// 批量指纹必须与逐文件指纹逐字节一致——跳过判定两条路径混用,分歧即全量重扫。
func TestWinnerDigestsMatchPerFileWinnerDigest(t *testing.T) {
	repository := NewDiscoveryIndexRepository(openTestStore(t))
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/a.jsonl", "a"), []collector.DiscoveryRecord{
			discoveryRecord(0, "shared", 100, 1, 5), discoveryRecord(1, "a-only", 200, 2, 4)}),
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/b.jsonl", "b"), []collector.DiscoveryRecord{
			discoveryRecord(0, "shared", 120, 3, 8)}),
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/loser.jsonl", "loser"), []collector.DiscoveryRecord{
			discoveryRecord(0, "shared", 120, 3, 1)}),
	})
	bulk, err := repository.WinnerDigests(context.Background(), discoveryRecordMetadata("/a.jsonl", "a").Scope())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/a.jsonl", "/b.jsonl"} {
		single, err := repository.WinnerDigest(context.Background(), discoveryWinnerQuery(path, 16))
		if err != nil {
			t.Fatal(err)
		}
		if bulk[path] != single || single == "" {
			t.Fatalf("%s bulk=%q single=%q, 两条路径的指纹必须一致", path, bulk[path], single)
		}
	}
	if _, found := bulk["/loser.jsonl"]; found || len(bulk) != 2 {
		t.Fatalf("无 winner 行的路径不应出现在批量结果里: %v", bulk)
	}
}
