package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestIngestCheckpointAdvancesInCommittedWriterOrder(t *testing.T) {
	store := openTestStore(t)
	first := usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &usage.CollectorCheckpoint{
		CollectorID: usage.SourceCodex,
		Scope:       "history",
		Cursor:      "offset-100",
		Offset:      100,
		TailHash:    "first",
		UpdatedAt:   time.Unix(20, 0).UTC(),
	}}
	if err := store.Ingest(context.Background(), first); err != nil {
		t.Fatal(err)
	}

	for _, next := range []usage.CollectorCheckpoint{
		{
			CollectorID: usage.SourceCodex,
			Scope:       "history",
			Cursor:      "offset-120",
			Offset:      120,
			TailHash:    "same-time",
			UpdatedAt:   first.Checkpoint.UpdatedAt,
		},
		{
			CollectorID: usage.SourceCodex,
			Scope:       "history",
			Cursor:      "rebuilt-offset-20",
			Path:        "rebuilt-history.jsonl",
			Offset:      20,
			TailHash:    "rebuilt",
			UpdatedAt:   first.Checkpoint.UpdatedAt.Add(-time.Second),
		},
	} {
		batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &next}
		if err := store.Ingest(context.Background(), batch); err != nil {
			t.Fatal(err)
		}
		got, found, err := store.LoadCheckpoint(context.Background(), next.CollectorID, next.Scope)
		if err != nil || !found {
			t.Fatalf("load committed checkpoint: found=%v err=%v", found, err)
		}
		if got.Cursor != next.Cursor || got.Path != next.Path || got.Offset != next.Offset || got.TailHash != next.TailHash || !got.UpdatedAt.Equal(next.UpdatedAt) {
			t.Fatalf("checkpoint = %#v, want %#v", got, next)
		}
	}
}
