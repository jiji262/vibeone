package store

import (
	"context"
	"testing"
	"time"
)

func TestEventJournalRetentionKeepsBoundedRecentWindow(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	for index := 0; index < eventJournalMaxRows+64; index++ {
		tx, err := store.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := AppendEventTx(ctx, tx, "usage:updated", map[string]int{"sessions": index}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if got := rowCount(t, store, "usage_event_journal"); got > eventJournalMaxRows {
		t.Fatalf("journal rows = %d, want <= %d", got, eventJournalMaxRows)
	}
	oldest, newest, err := store.UsageEventBounds(ctx)
	if err != nil || oldest <= 1 || newest != int64(eventJournalMaxRows+64) {
		t.Fatalf("journal bounds = %d..%d err=%v", oldest, newest, err)
	}

	staleAt := time.Now().UTC().Add(-eventJournalMaxAge - time.Second)
	if _, err := store.db.Exec(`UPDATE usage_event_journal SET created_at=? WHERE cursor=?`, timestamp(staleAt), oldest); err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AppendEventTx(ctx, tx, "usage:updated", map[string]int{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	retainedOldest, _, err := store.UsageEventBounds(ctx)
	if err != nil || retainedOldest <= oldest {
		t.Fatalf("expired event survived: old=%d retained=%d err=%v", oldest, retainedOldest, err)
	}
}
