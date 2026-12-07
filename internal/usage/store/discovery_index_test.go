package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage/collector"
)

func TestDiscoveryIndexRepositorySurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	repository := NewDiscoveryIndexRepository(first)
	entry := testDiscoveryEntry("/history/session.jsonl", "change-1", `{"nativeId":"session"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	got, found, err := NewDiscoveryIndexRepository(second).Load(context.Background(), entry.Metadata)
	if err != nil || !found || string(got.Payload) != string(entry.Payload) || got.PayloadChecksum == "" {
		t.Fatalf("restart Load() = %#v, %t, %v", got, found, err)
	}
}

func TestDiscoveryIndexChecksumCorruptionIsAMiss(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	entry := testDiscoveryEntry("/history/corrupt.jsonl", "change-1", `{"nativeId":"corrupt"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`UPDATE discovery_index SET payload_checksum='sha256:deadbeef'`); err != nil {
		t.Fatal(err)
	}
	if _, found, err := repository.Load(context.Background(), entry.Metadata); err != nil || found {
		t.Fatalf("corrupt Load() found/error = %t/%v, want clean miss", found, err)
	}
}

func TestDiscoveryIndexEmptyChecksumCorruptionIsAMiss(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	entry := testDiscoveryEntry("/history/empty-checksum.jsonl", "change-1", `{"nativeId":"before"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`UPDATE discovery_index SET payload=?,payload_checksum=''`, []byte(`{"nativeId":"after"}`)); err != nil {
		t.Fatal(err)
	}
	if _, found, err := repository.Load(context.Background(), entry.Metadata); err != nil || found {
		t.Fatalf("empty-checksum Load() found/error = %t/%v, want clean miss", found, err)
	}
}

func TestDiscoveryIndexChangeTokenInvalidatesRestoredMetadata(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	entry := testDiscoveryEntry("/history/rewrite.jsonl", "change-before", `{"nativeId":"rewrite"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err != nil {
		t.Fatal(err)
	}
	rewritten := entry.Metadata
	rewritten.ChangeToken = "change-after"
	if _, found, err := repository.Load(context.Background(), rewritten); err != nil || found {
		t.Fatalf("same-size/restored-mtime Load() found/error = %t/%v, want miss", found, err)
	}
}

func TestDiscoveryIndexVersionsParticipateInLookup(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	entry := testDiscoveryEntry("/history/versioned.jsonl", "change-1", `{"nativeId":"versioned"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*collector.DiscoveryIndexMetadata){
		func(metadata *collector.DiscoveryIndexMetadata) { metadata.IndexVersion = "index-v2" },
		func(metadata *collector.DiscoveryIndexMetadata) { metadata.ParserVersion = "parser-v2" },
	} {
		probe := entry.Metadata
		mutate(&probe)
		if _, found, err := repository.Load(context.Background(), probe); err != nil || found {
			t.Fatalf("version-mismatch Load() found/error = %t/%v", found, err)
		}
	}
}

func TestDiscoveryIndexRejectsNonCompactOrOversizedPayload(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	entries := []collector.DiscoveryIndexEntry{
		testDiscoveryEntry("/history/spaced.jsonl", "change-1", `{ "nativeId": "spaced" }`),
		testDiscoveryEntry("/history/large.jsonl", "change-2", string(bytes.Repeat([]byte{'x'}, collector.MaxDiscoveryIndexPayloadBytes+1))),
	}
	for _, entry := range entries {
		if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err == nil {
			t.Fatalf("Upsert() accepted invalid payload for %q", entry.Metadata.Path)
		}
	}
	if got := rowCount(t, db, "discovery_index"); got != 0 {
		t.Fatalf("invalid payloads persisted %d rows", got)
	}
}

func TestDiscoveryIndexUpsertTransactionFailureIsAtomic(t *testing.T) {
	db := openTestStore(t)
	if _, err := db.db.Exec(`CREATE TRIGGER reject_discovery_insert BEFORE INSERT ON discovery_index
		WHEN NEW.path='/history/fail.jsonl' BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	repository := NewDiscoveryIndexRepository(db)
	entries := []collector.DiscoveryIndexEntry{
		testDiscoveryEntry("/history/good.jsonl", "change-1", `{"nativeId":"good"}`),
		testDiscoveryEntry("/history/fail.jsonl", "change-2", `{"nativeId":"fail"}`),
	}
	if err := repository.Upsert(context.Background(), entries); err == nil {
		t.Fatal("Upsert() succeeded despite injected transaction failure")
	}
	if got := rowCount(t, db, "discovery_index"); got != 0 {
		t.Fatalf("failed transaction left %d discovery rows", got)
	}
}

func TestDiscoveryIndexCanceledMutationsLeaveRowsUnchanged(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	entry := testDiscoveryEntry("/history/keep.jsonl", "change-1", `{"nativeId":"keep"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	operations := []func(context.Context) error{
		func(ctx context.Context) error {
			return repository.Upsert(ctx, []collector.DiscoveryIndexEntry{
				testDiscoveryEntry("/history/new.jsonl", "change-2", `{"nativeId":"new"}`)})
		},
		func(ctx context.Context) error {
			return repository.Prune(ctx, entry.Metadata.Scope(), []string{entry.Metadata.Path})
		},
		func(ctx context.Context) error {
			return repository.Invalidate(ctx, []collector.DiscoveryIndexKey{entry.Metadata.Key()})
		},
	}
	for index, operation := range operations {
		if err := operation(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("operation %d error = %v", index, err)
		}
	}
	if got := rowCount(t, db, "discovery_index"); got != 1 {
		t.Fatalf("canceled mutations changed row count to %d", got)
	}
}

func TestDiscoveryIndexCancellationWinsBeforePayloadValidation(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	invalid := testDiscoveryEntry("/history/invalid.jsonl", "change-1", `{ "not":"compact" }`)
	if err := repository.Upsert(canceled, []collector.DiscoveryIndexEntry{invalid}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Upsert() error = %v", err)
	}
}

func TestDiscoveryIndexPruneAndInvalidateAreScoped(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	keep := testDiscoveryEntry("/history/keep.jsonl", "change-1", `{"nativeId":"keep"}`)
	drop := testDiscoveryEntry("/history/drop.jsonl", "change-2", `{"nativeId":"drop"}`)
	other := testDiscoveryEntry("/history/other.jsonl", "change-3", `{"nativeId":"other"}`)
	other.Metadata.SourceID = "other-source"
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{keep, drop, other}); err != nil {
		t.Fatal(err)
	}
	if err := repository.Prune(context.Background(), keep.Metadata.Scope(), []string{keep.Metadata.Path}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := repository.Load(context.Background(), drop.Metadata); found {
		t.Fatal("Prune() retained dropped path")
	}
	if _, found, _ := repository.Load(context.Background(), other.Metadata); !found {
		t.Fatal("Prune() crossed source scope")
	}
	if err := repository.Invalidate(context.Background(), []collector.DiscoveryIndexKey{keep.Metadata.Key()}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := repository.Load(context.Background(), keep.Metadata); found {
		t.Fatal("Invalidate() retained key")
	}
}

func TestDiscoveryIndexPruneHandlesMoreThanSQLiteVariableLimit(t *testing.T) {
	db := openTestStore(t)
	repository := NewDiscoveryIndexRepository(db)
	entry := testDiscoveryEntry("/history/keep-large.jsonl", "change-1", `{"nativeId":"keep"}`)
	if err := repository.Upsert(context.Background(), []collector.DiscoveryIndexEntry{entry}); err != nil {
		t.Fatal(err)
	}
	keepPaths := make([]string, 32_764)
	keepPaths[0] = entry.Metadata.Path
	for index := 1; index < len(keepPaths); index++ {
		keepPaths[index] = fmt.Sprintf("/history/not-present-%d.jsonl", index)
	}
	if err := repository.Prune(context.Background(), entry.Metadata.Scope(), keepPaths); err != nil {
		t.Fatal(err)
	}
	if _, found, err := repository.Load(context.Background(), entry.Metadata); err != nil || !found {
		t.Fatalf("large Prune() retained/error = %t/%v", found, err)
	}
}

func TestDiscoveryIndexBulkScopeAndActiveGenerations(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	repository := NewDiscoveryIndexRepository(db)
	first := testDiscoveryEntry("/history/a.jsonl", "tok-a", `{"nativeId":"a"}`)
	second := testDiscoveryEntry("/history/b.jsonl", "tok-b", `{"nativeId":"b"}`)
	other := testDiscoveryEntry("/history/other.jsonl", "tok-c", `{"nativeId":"c"}`)
	other.Metadata.SourceID = "claude-code"

	if err := repository.Upsert(ctx, []collector.DiscoveryIndexEntry{first, second, other}); err != nil {
		t.Fatal(err)
	}
	scoped, err := repository.ListScope(ctx, first.Metadata.Scope())
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped) != 2 || scoped[first.Metadata.Path].Metadata.ChangeToken != "tok-a" ||
		scoped[second.Metadata.Path].Metadata.ChangeToken != "tok-b" {
		t.Fatalf("ListScope = %+v", scoped)
	}

	stage, err := repository.BeginRecordStage(ctx, first.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CommitRecordStages(ctx, []collector.DiscoveryRecordCommit{
		{Stage: stage, Entry: first},
	}); err != nil {
		t.Fatal(err)
	}
	active, err := repository.ListActiveGenerations(ctx, first.Metadata.Scope())
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[first.Metadata.Path].ChangeToken != "tok-a" {
		t.Fatalf("ListActiveGenerations = %+v", active)
	}
}

func testDiscoveryEntry(path, token, payload string) collector.DiscoveryIndexEntry {
	return collector.DiscoveryIndexEntry{Metadata: collector.DiscoveryIndexMetadata{
		SourceID: "codex", IndexVersion: "index-v1", ParserVersion: "parser-v1",
		Path: path, FileID: "file:" + filepath.Base(path), Size: 128,
		ModifiedAt: time.Unix(123, 456000).UTC(), ChangeToken: token,
	}, Payload: []byte(payload)}
}
