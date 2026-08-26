package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage/collector"
)

func TestDiscoveryRecordStagesActivateAtomicallyAcrossRestart(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	repository := NewDiscoveryIndexRepository(first)
	commits := []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/a.jsonl", "old-a"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "shared", 100, 1, 5)}),
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/b.jsonl", "old-b"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "shared", 120, 2, 8)}),
	}
	commitDiscoveryRecords(t, repository, commits)
	repository.requireDiscoveryWinner(t, "/b.jsonl", winnerAt("shared", 2, 8))
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	NewDiscoveryIndexRepository(second).requireDiscoveryWinner(t, "/b.jsonl", winnerAt("shared", 2, 8))
}

func TestDiscoveryRecordActiveGenerationRequiresCommittedMatchingMetadata(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	metadata := discoveryRecordMetadata("/active.jsonl", "active")
	commit := repository.stageDiscoveryRecords(t, metadata, []collector.DiscoveryRecord{
		discoveryRecord(0, "active-call", 100, 1, 5),
	})
	active, err := repository.HasActiveRecordGeneration(context.Background(), metadata)
	if err != nil || active {
		t.Fatalf("staging generation active/error = %t/%v", active, err)
	}
	commitDiscoveryRecords(t, repository, []collector.DiscoveryRecordCommit{commit})
	active, err = repository.HasActiveRecordGeneration(context.Background(), metadata)
	if err != nil || !active {
		t.Fatalf("committed generation active/error = %t/%v", active, err)
	}
	changed := metadata
	changed.ChangeToken = "changed"
	active, err = repository.HasActiveRecordGeneration(context.Background(), changed)
	if err != nil || active {
		t.Fatalf("mismatched generation active/error = %t/%v", active, err)
	}
}

func TestDiscoveryRecordFailedRunKeepsEveryOldWinner(t *testing.T) {
	database := openTestStore(t)
	repository := NewDiscoveryIndexRepository(database)
	oldMetadata := []collector.DiscoveryIndexMetadata{
		discoveryRecordMetadata("/a.jsonl", "old-a"),
		discoveryRecordMetadata("/b.jsonl", "old-b"),
	}
	oldCommits := []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, oldMetadata[0], []collector.DiscoveryRecord{
			discoveryRecord(0, "shared", 100, 1, 10), discoveryRecord(1, "a-only", 200, 2, 4),
		}),
		repository.stageDiscoveryRecords(t, oldMetadata[1], []collector.DiscoveryRecord{
			discoveryRecord(0, "shared", 100, 1, 5), discoveryRecord(1, "b-only", 200, 2, 6),
		}),
	}
	commitDiscoveryRecords(t, repository, oldCommits)

	newCommits := []collector.DiscoveryRecordCommit{
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/a.jsonl", "new-a"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "shared", 300, 3, 1)}),
		repository.stageDiscoveryRecords(t, discoveryRecordMetadata("/b.jsonl", "new-b"),
			[]collector.DiscoveryRecord{discoveryRecord(0, "shared", 300, 3, 20)}),
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := repository.CommitRecordStages(canceled, newCommits); !errors.Is(err, context.Canceled) {
		t.Fatalf("CommitRecordStages() error = %v, want context.Canceled", err)
	}
	repository.requireDiscoveryWinner(t, "/a.jsonl", winnerAt("shared", 1, 10))
	repository.requireDiscoveryWinner(t, "/a.jsonl", winnerAt("a-only", 2, 4))
	repository.requireDiscoveryWinner(t, "/b.jsonl", winnerAt("b-only", 2, 6))
	for _, metadata := range oldMetadata {
		if _, found, err := repository.Load(context.Background(), metadata); err != nil || !found {
			t.Fatalf("old compact index %q found/error = %t/%v", metadata.Path, found, err)
		}
	}
}

func (repository *DiscoveryIndexRepository) stageDiscoveryRecords(t *testing.T,
	metadata collector.DiscoveryIndexMetadata, records []collector.DiscoveryRecord,
) collector.DiscoveryRecordCommit {
	t.Helper()
	stage, err := repository.BeginRecordStage(context.Background(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.AppendRecordPage(context.Background(), stage, records); err != nil {
		t.Fatal(err)
	}
	return collector.DiscoveryRecordCommit{Stage: stage, Entry: collector.DiscoveryIndexEntry{
		Metadata: metadata, Payload: []byte(`{"version":2}`),
	}}
}

func commitDiscoveryRecords(t *testing.T, repository *DiscoveryIndexRepository,
	commits []collector.DiscoveryRecordCommit,
) {
	t.Helper()
	if err := repository.CommitRecordStages(context.Background(), commits); err != nil {
		t.Fatal(err)
	}
}

type discoveryWinnerExpectation struct {
	key   string
	line  int64
	score int64
}

func winnerAt(key string, line, score int64) discoveryWinnerExpectation {
	return discoveryWinnerExpectation{key: key, line: line, score: score}
}

func (repository *DiscoveryIndexRepository) requireDiscoveryWinner(t *testing.T,
	path string, expected discoveryWinnerExpectation,
) {
	t.Helper()
	rows, err := repository.LoadWinnerPage(context.Background(), collector.DiscoveryWinnerQuery{
		DiscoveryIndexScope: discoveryRecordMetadata(path, "probe").Scope(), Path: path,
		Limit: collector.MaxDiscoveryWinnerPage,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Key == expected.key && row.LineNumber == expected.line && row.Score == expected.score {
			return
		}
	}
	t.Fatalf("winner %q line=%d score=%d missing from %#v",
		expected.key, expected.line, expected.score, rows)
}

func discoveryRecordMetadata(path, token string) collector.DiscoveryIndexMetadata {
	return collector.DiscoveryIndexMetadata{
		SourceID: "claude-code", IndexVersion: "claude-discovery-v2", ParserVersion: "claude-jsonl-v1",
		Path: path, FileID: "file:" + filepath.Base(path), Size: 512,
		ModifiedAt: time.Unix(456, 789000).UTC(), ChangeToken: token,
	}
}

func discoveryRecord(ordinal int64, key string, metrics ...int64) collector.DiscoveryRecord {
	if len(metrics) != 3 {
		panic("discovery record requires end, line, and score")
	}
	return collector.DiscoveryRecord{
		Ordinal: ordinal, Key: key, EndOffset: metrics[0], LineNumber: metrics[1], Score: metrics[2],
	}
}
