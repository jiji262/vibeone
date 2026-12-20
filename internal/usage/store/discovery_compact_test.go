package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage/collector"
)

func TestDiscoveryStageKeepsOneBestRowPerKey(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	commit := repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/a", "v1"), []collector.DiscoveryRecord{
		discoveryRecord(0, "a", 10, 1, 2), discoveryRecord(1, "a", 20, 2, 5),
		discoveryRecord(2, "a", 30, 3, 5), discoveryRecord(3, "b", 40, 4, 1), discoveryRecord(4, "a", 50, 5, 3),
	})
	ctx := context.Background()
	// 页尾那条没有留行,但接续校验仍以它为准。
	overlapping := []collector.DiscoveryRecord{discoveryRecord(4, "a", 50, 5, 7)}
	if err := repository.AppendRecordPage(ctx, commit.Stage, overlapping); err == nil {
		t.Fatal("overlapping page accepted")
	}
	// 后一页:同分不顶替先到的,更高分才顶替。
	next := []collector.DiscoveryRecord{discoveryRecord(5, "a", 60, 6, 5), discoveryRecord(6, "b", 70, 7, 9)}
	if err := repository.AppendRecordPage(ctx, commit.Stage, next); err != nil {
		t.Fatal(err)
	}
	if got := rowCount(t, db, "discovery_records"); got != 2 {
		t.Fatalf("stored %d rows, want one per key", got)
	}
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{commit})
	winners := loadDiscoveryWinners(t, repository, "/a")
	if len(winners) != 2 || winners[0].LineNumber != 2 || winners[1].LineNumber != 7 || winners[1].Score != 9 {
		t.Fatalf("winners = %+v", winners)
	}
}

func TestDiscoveryWinnerIsChosenAcrossActiveFilesOfOneScope(t *testing.T) {
	repository := NewDiscoveryIndexRepository(openTestStore(t))
	foreign := discoveryRecordMetadata("/foreign.jsonl", "foreign")
	foreign.SourceID = "codex"
	tie := func(score int64) []collector.DiscoveryRecord {
		return []collector.DiscoveryRecord{discoveryRecord(0, "shared", 100, 1, score)}
	}
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/b.jsonl", "b"), tie(5)),
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/a.jsonl", "a"), tie(5)),
		repository.stageDiscoveryRecords(t, foreign, tie(99)),
	})
	// 未提交的一代不参与评选。
	staged := repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/c.jsonl", "c"), tie(50))
	repository.requireDiscoveryWinner(t, "/a.jsonl", winnerAt("shared", 1, 5))
	if rows := loadDiscoveryWinners(t, repository, "/b.jsonl"); len(rows) != 0 {
		t.Fatalf("tie must go to the smaller path, /b.jsonl kept %+v", rows)
	}
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{staged})
	repository.requireDiscoveryWinner(t, "/c.jsonl", winnerAt("shared", 1, 50))
	if rows := loadDiscoveryWinners(t, repository, "/a.jsonl"); len(rows) != 0 {
		t.Fatalf("outscored path kept %+v", rows)
	}
}

func TestAppendingToOldStageRenewsActivity(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	ctx := context.Background()
	stage, err := repository.BeginRecordStage(ctx, discoveryRecordMetadata("/active", "long-scan"))
	if err != nil {
		t.Fatal(err)
	}
	backdateDiscoveryStage(t, db, stage.ID, time.Now().Add(-2*staleDiscoveryStageAge))
	if err := repository.AppendRecordPage(ctx, stage, []collector.DiscoveryRecord{discoveryRecord(0, "key", 1, 1, 1)}); err != nil {
		t.Fatal(err)
	}
	if err := repository.Prune(ctx, stage.Metadata.Scope(), nil); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "discovery_records") != 1 {
		t.Fatal("active stage was reclaimed")
	}
}

// 判定胜者要按键去找对手,每行一次索引探测;反过来逐个文件代际去试,几千个文件时每轮扫描都要几分钟。
func TestDiscoveryWinnerQueriesProbeRivalsByKey(t *testing.T) {
	db := openTestStore(t)
	for name, query := range map[string]struct {
		statement string
		args      []any
	}{
		"page":    {discoveryWinnerPageSQL, []any{"claude", "v1", "v1", "/a", 0, 0, 0, 10}},
		"digest":  {discoveryWinnerDigestSQL, []any{"claude", "v1", "v1", "/a", 0, 0}},
		"digests": {discoveryWinnerDigestsSQL, []any{"claude", "v1", "v1"}},
	} {
		t.Run(name, func(t *testing.T) {
			plan := explainQueryPlan(t, db, query.statement, query.args)
			if !strings.Contains(plan, "SEARCH o USING COVERING INDEX discovery_records_key_idx (record_key=?)") {
				t.Fatalf("rivals are not looked up by key:\n%s", plan)
			}
		})
	}
}
