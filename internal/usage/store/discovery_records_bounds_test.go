package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"cursor/internal/usage/collector"
)

func TestDiscoveryRecordPagesEnforceBoundsAndCrossPageOrder(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	stage, err := repository.BeginRecordStage(context.Background(),
		discoveryRecordMetadata("/ordered.jsonl", "ordered"))
	if err != nil {
		t.Fatal(err)
	}
	first := []collector.DiscoveryRecord{discoveryRecord(10, "first", 100, 1, 1)}
	if err := repository.AppendRecordPage(context.Background(), stage, first); err != nil {
		t.Fatal(err)
	}
	invalid := []collector.DiscoveryRecord{discoveryRecord(11, "second", 90, 2, 1)}
	if err := repository.AppendRecordPage(context.Background(), stage, invalid); err == nil {
		t.Fatal("AppendRecordPage() accepted a regressed cross-page offset")
	}
	oversized := make([]collector.DiscoveryRecord, collector.MaxDiscoveryRecordPage+1)
	for index := range oversized {
		overSizedOrdinal := int64(index + 20)
		oversized[index] = discoveryRecord(overSizedOrdinal, fmt.Sprintf("key-%d", index),
			overSizedOrdinal+100, overSizedOrdinal, 1)
	}
	if err := repository.AppendRecordPage(context.Background(), stage, oversized); err == nil {
		t.Fatal("AppendRecordPage() accepted an oversized page")
	}
	if got := rowCount(t, database, "discovery_record_entries"); got != 1 {
		t.Fatalf("invalid pages left %d rows, want 1", got)
	}
}

func TestDiscoveryRecordCancellationWinsBeforeValidationOrMutation(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := repository.BeginRecordStage(canceled, collector.DiscoveryIndexMetadata{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("BeginRecordStage() error = %v, want context.Canceled", err)
	}
	if got := rowCount(t, database, "discovery_record_generations"); got != 0 {
		t.Fatalf("canceled begin created %d generations", got)
	}
}

func TestDiscoveryRecordWinnerPaginationDigestAndCancellation(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	path := "/paged.jsonl"
	records := []collector.DiscoveryRecord{
		discoveryRecord(0, "alpha", 100, 1, 3),
		discoveryRecord(1, "beta", 200, 2, 5),
		discoveryRecord(2, "gamma", 300, 3, 7),
	}
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata(path, "paged"), records),
	})
	query := discoveryWinnerQuery(path, 2)
	first, err := repository.LoadWinnerPage(context.Background(), query)
	requireDiscoveryPage(t, discoveryPageExpectation{first, err, []string{"alpha", "beta"}})
	query.AfterLine = first[1].LineNumber
	second, err := repository.LoadWinnerPage(context.Background(), query)
	requireDiscoveryPage(t, discoveryPageExpectation{second, err, []string{"gamma"}})
	query = discoveryWinnerQuery(path, collector.MaxDiscoveryWinnerPage)
	query.EndOffset = 150
	bounded, err := repository.LoadWinnerPage(context.Background(), query)
	requireDiscoveryPage(t, discoveryPageExpectation{bounded, err, []string{"alpha"}})
	query.EndOffset = 0
	requireDiscoveryDigest(t, discoveryDigestExpectation{repository, query, records})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := repository.LoadWinnerPage(canceled, query); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled LoadWinnerPage() error = %v", err)
	}
}

type discoveryPageExpectation struct {
	page []collector.DiscoveryRecord
	err  error
	keys []string
}

func requireDiscoveryPage(t *testing.T, expected discoveryPageExpectation) {
	t.Helper()
	if expected.err != nil || len(expected.page) != len(expected.keys) {
		t.Fatalf("winner page = %#v, %v", expected.page, expected.err)
	}
	for index, key := range expected.keys {
		if expected.page[index].Key != key {
			t.Fatalf("winner page = %#v, want keys %v", expected.page, expected.keys)
		}
	}
}

type discoveryDigestExpectation struct {
	repository *DiscoveryIndexRepository
	query      collector.DiscoveryWinnerQuery
	records    []collector.DiscoveryRecord
}

func requireDiscoveryDigest(t *testing.T, expected discoveryDigestExpectation) {
	t.Helper()
	digest, err := expected.repository.WinnerDigest(context.Background(), expected.query)
	if err != nil || digest != expectedDiscoveryWinnerDigest(expected.records) {
		t.Fatalf("WinnerDigest() = %q, %v", digest, err)
	}
}

func TestDiscoveryRecordPruneAndInvalidateRebuildWinners(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	a := discoveryRecordMetadata("/keep.jsonl", "keep")
	b := discoveryRecordMetadata("/drop.jsonl", "drop")
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, a,
			[]collector.DiscoveryRecord{discoveryRecord(0, "keep-key", 100, 1, 3)}),
		repository.stageDiscoveryRecords(t, b,
			[]collector.DiscoveryRecord{discoveryRecord(0, "drop-key", 100, 1, 4)}),
	})
	if err := repository.Prune(context.Background(), a.Scope(), []string{a.Path}); err != nil {
		t.Fatal(err)
	}
	repository.requireDiscoveryWinner(t, a.Path, winnerAt("keep-key", 1, 3))
	if rows := loadDiscoveryWinners(t, repository, b.Path); len(rows) != 0 {
		t.Fatalf("pruned path retained winners: %#v", rows)
	}
	if err := repository.Invalidate(context.Background(), []collector.DiscoveryIndexKey{a.Key()}); err != nil {
		t.Fatal(err)
	}
	if rows := loadDiscoveryWinners(t, repository, a.Path); len(rows) != 0 {
		t.Fatalf("invalidated path retained winners: %#v", rows)
	}
	if got := rowCount(t, database, "discovery_active_generations"); got != 0 {
		t.Fatalf("prune/invalidate retained %d active generations", got)
	}
}

func TestDiscoveryRecordActivationFailureKeepsOldGeneration(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	old := discoveryRecordMetadata("/failure.jsonl", "old")
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, old,
			[]collector.DiscoveryRecord{discoveryRecord(0, "key", 100, 1, 5)}),
	})
	next := repository.stageDiscoveryRecords(t, discoveryRecordMetadata(old.Path, "next"),
		[]collector.DiscoveryRecord{discoveryRecord(0, "key", 200, 2, 9)})
	if _, err := database.db.Exec(`CREATE TRIGGER fail_discovery_activation BEFORE UPDATE
		ON discovery_active_generations BEGIN SELECT RAISE(ABORT,'injected activation failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := repository.CommitRecordStages(context.Background(), []collector.DiscoveryRecordCommit{next}); err == nil {
		t.Fatal("CommitRecordStages() succeeded despite injected activation failure")
	}
	repository.requireDiscoveryWinner(t, old.Path, winnerAt("key", 1, 5))
	if _, found, err := repository.Load(context.Background(), old); err != nil || !found {
		t.Fatalf("old compact index found/error = %t/%v", found, err)
	}
}

func discoveryWinnerQuery(path string, limit int) collector.DiscoveryWinnerQuery {
	return collector.DiscoveryWinnerQuery{
		DiscoveryIndexScope: discoveryRecordMetadata(path, "probe").Scope(), Path: path, Limit: limit,
	}
}

func loadDiscoveryWinners(t *testing.T, repository *DiscoveryIndexRepository,
	path string,
) []collector.DiscoveryRecord {
	t.Helper()
	rows, err := repository.LoadWinnerPage(context.Background(),
		discoveryWinnerQuery(path, collector.MaxDiscoveryWinnerPage))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// 新契约:O(1) 聚合指纹(agg1:count-sumLine-sumOffset-sumScore)。逐行 SHA 的旧
// 算法每次 skip 要读全部 winner 行,大文件十几秒,已被替换。
func expectedDiscoveryWinnerDigest(records []collector.DiscoveryRecord) string {
	var count, sumLine, sumOffset, sumScore int64
	for _, record := range records {
		count++
		sumLine += record.LineNumber
		sumOffset += record.EndOffset
		sumScore += record.Score
	}
	return fmt.Sprintf("agg1:%d-%d-%d-%d", count, sumLine, sumOffset, sumScore)
}
