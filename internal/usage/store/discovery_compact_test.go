package store

import (
	"context"
	"cursor/internal/usage/collector"
	"testing"
	"time"
)

func TestDiscoveryPageStoresOnlyCandidatesAndTail(t *testing.T) {
	db := openTestStore(t)
	repo := NewDiscoveryIndexRepository(db)
	stage := repo.stageDiscoveryRecords(t, discoveryRecordMetadata("/a", "v1"), []collector.DiscoveryRecord{
		discoveryRecord(0, "a", 10, 1, 2), discoveryRecord(1, "a", 20, 2, 5),
		discoveryRecord(2, "a", 30, 3, 5), discoveryRecord(3, "b", 40, 4, 1), discoveryRecord(4, "a", 50, 5, 3),
	})
	if got := rowCount(t, db, "discovery_record_entries"); got != 3 {
		t.Fatalf("stored %d rows, want 3", got)
	}
	if err := repo.AppendRecordPage(context.Background(), stage.Stage, []collector.DiscoveryRecord{discoveryRecord(4, "a", 50, 5, 7)}); err == nil {
		t.Fatal("overlapping page accepted")
	}
	commitDiscoveryRecords(t, repo, []collector.DiscoveryRecordCommit{stage})
	winners, err := repo.LoadWinnerPage(context.Background(), collector.DiscoveryWinnerQuery{DiscoveryIndexScope: stage.Stage.Metadata.Scope(), Path: "/a", Limit: 10})
	if err != nil || len(winners) != 2 || winners[0].LineNumber != 2 {
		t.Fatalf("winners %v err %v", winners, err)
	}
}

func TestDrainDiscoveryBacklogAcrossTransactions(t *testing.T) {
	db := openTestStore(t)
	repo := NewDiscoveryIndexRepository(db)
	ctx := context.Background()
	stage, err := repo.BeginRecordStage(ctx, discoveryRecordMetadata("/stale", "old"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.db.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
	INSERT INTO discovery_record_entries SELECT ?,n,'key',n,n,1 FROM seq`, discoveryRecordGCRows+1, stage.ID)
	if err != nil {
		t.Fatal(err)
	}
	backdateDiscoveryStage(t, db, stage.ID, time.Now().Add(-2*staleDiscoveryStageAge))
	if err := db.drainDiscoveryBacklog(ctx); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "discovery_record_entries") != 0 || rowCount(t, db, "discovery_record_generations") != 0 {
		t.Fatal("unreachable discovery rows remain")
	}
}

func TestAppendingToOldStageRenewsActivity(t *testing.T) {
	db := openTestStore(t)
	repo := NewDiscoveryIndexRepository(db)
	ctx := context.Background()
	stage, err := repo.BeginRecordStage(ctx, discoveryRecordMetadata("/active", "long-scan"))
	if err != nil {
		t.Fatal(err)
	}
	backdateDiscoveryStage(t, db, stage.ID, time.Now().Add(-3*staleDiscoveryStageAge/4))
	if err := repo.AppendRecordPage(ctx, stage, []collector.DiscoveryRecord{discoveryRecord(0, "key", 1, 1, 1)}); err != nil {
		t.Fatal(err)
	}
	backdateDiscoveryStage(t, db, stage.ID, time.Now().Add(-2*staleDiscoveryStageAge))
	if err := db.drainDiscoveryBacklog(ctx); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, db, "discovery_record_entries") != 1 {
		t.Fatal("active stage was reclaimed")
	}
}
