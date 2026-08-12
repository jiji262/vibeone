package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage/collector"
)

func TestDiscoveryRecordCommitReclaimsSupersededGenerations(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/rotating.jsonl", "old"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "key", 100, 1, 5)}),
	})
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/rotating.jsonl", "new"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "key", 200, 2, 9)}),
	})
	repository.requireDiscoveryWinner(t, "/rotating.jsonl", winnerAt("key", 2, 9))
	if got := rowCount(t, database, "discovery_record_generations"); got != 1 {
		t.Fatalf("superseded generations retained = %d, want 1", got)
	}
	if got := rowCount(t, database, "discovery_record_entries"); got != 1 {
		t.Fatalf("superseded entries retained = %d, want 1", got)
	}
}

func TestDiscoveryRecordPruneAndInvalidateReclaimGenerations(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	keep := discoveryRecordMetadata("/keep.jsonl", "keep")
	drop := discoveryRecordMetadata("/drop.jsonl", "drop")
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, keep,
			[]collector.DiscoveryRecord{discoveryRecord(0, "keep-key", 100, 1, 3)}),
		repository.stageDiscoveryRecords(t, drop,
			[]collector.DiscoveryRecord{discoveryRecord(0, "drop-key", 100, 1, 4)}),
	})
	if err := repository.Prune(context.Background(), keep.Scope(), []string{keep.Path}); err != nil {
		t.Fatal(err)
	}
	if got := rowCount(t, database, "discovery_record_generations"); got != 1 {
		t.Fatalf("pruned generations retained = %d, want 1", got)
	}
	if err := repository.Invalidate(context.Background(),
		[]collector.DiscoveryIndexKey{keep.Key()}); err != nil {
		t.Fatal(err)
	}
	if got := rowCount(t, database, "discovery_record_generations"); got != 0 {
		t.Fatalf("invalidated generations retained = %d, want 0", got)
	}
	if got := rowCount(t, database, "discovery_record_entries"); got != 0 {
		t.Fatalf("invalidated entries retained = %d, want 0", got)
	}
}

func TestDiscoveryRecordMaintenanceKeepsFreshStagesAndDropsStaleOnes(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	stale, err := repository.BeginRecordStage(context.Background(),
		discoveryRecordMetadata("/stale.jsonl", "stale"))
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.AppendRecordPage(context.Background(), stale,
		[]collector.DiscoveryRecord{discoveryRecord(0, "stale-key", 100, 1, 2)}); err != nil {
		t.Fatal(err)
	}
	backdateDiscoveryStage(t, database, stale.ID, time.Now().UTC().Add(-48*time.Hour))
	fresh, err := repository.BeginRecordStage(context.Background(),
		discoveryRecordMetadata("/fresh.jsonl", "fresh"))
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.AppendRecordPage(context.Background(), fresh,
		[]collector.DiscoveryRecord{discoveryRecord(0, "fresh-key", 100, 1, 2)}); err != nil {
		t.Fatal(err)
	}
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/active.jsonl", "active"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "active-key", 100, 1, 7)}),
	})
	if got := rowCount(t, database, "discovery_record_generations"); got != 2 {
		t.Fatalf("generations after maintenance = %d, want 2 (fresh stage + active)", got)
	}
	if err := repository.AppendRecordPage(context.Background(), fresh,
		[]collector.DiscoveryRecord{discoveryRecord(1, "fresh-next", 200, 2, 2)}); err != nil {
		t.Fatalf("fresh stage was reclaimed by maintenance: %v", err)
	}
}

func backdateDiscoveryStage(t *testing.T, database *Store, generationID string, when time.Time) {
	t.Helper()
	if _, err := database.db.Exec(`UPDATE discovery_record_generations SET created_at=? WHERE generation_id=?`,
		when.UnixMicro(), generationID); err != nil {
		t.Fatal(err)
	}
}
