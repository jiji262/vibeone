package collector

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestCoordinatorOwnsCompleteCheckpointIdentityAndTime(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	store := newRecordingStore()
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{
		Path: "current.jsonl", Scope: "current", Identity: testIdentity("current"), Size: 20,
	}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		checkpoint := usage.CollectorCheckpoint{
			CollectorID: "foreign", Scope: "foreign", Path: "foreign.jsonl", Offset: 15,
			UpdatedAt: now.Add(24 * time.Hour),
		}
		return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint}, usage.CollectReport{}, nil
	}
	coordinator := NewCoordinator(store, source)
	coordinator.now = func() time.Time { return now }
	_, err := coordinator.Run(context.Background(), usage.DefaultSettings())
	if err != nil || len(store.ingested) != 1 {
		t.Fatalf("run = ingested %#v, error %v", store.ingested, err)
	}
	checkpoint := store.ingested[0].Checkpoint
	if checkpoint.CollectorID != usage.SourceCodex || checkpoint.Scope != "current" || checkpoint.Path != "current.jsonl" {
		t.Fatalf("checkpoint identity = %#v", checkpoint)
	}
	if !checkpoint.UpdatedAt.Equal(now) {
		t.Fatalf("checkpoint time = %s, want coordinator time %s", checkpoint.UpdatedAt, now)
	}
}

func TestCoordinatorRejectsUnsafeCheckpointOffsets(t *testing.T) {
	tests := []struct {
		name, scope       string
		candidate, cursor int64
		checkpoint        int64
	}{
		{name: "negative", scope: "negative", candidate: 20, checkpoint: -1},
		{name: "backward", scope: "backward", candidate: 20, cursor: 10, checkpoint: 9},
		{name: "beyond snapshot", scope: "beyond", candidate: 20, checkpoint: 21},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := newRecordingStore()
			store.checkpoints[test.scope] = usage.CollectorCheckpoint{Offset: test.cursor}
			source := checkpointCollector(test.scope, test.candidate, test.checkpoint)
			_, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
			if err == nil || len(store.ingested) != 0 {
				t.Fatalf("unsafe offset run = ingested %#v, error %v", store.ingested, err)
			}
		})
	}
}

func TestCoordinatorAllowsCheckpointResetAfterTruncation(t *testing.T) {
	store := newRecordingStore()
	store.checkpoints["truncated"] = usage.CollectorCheckpoint{Offset: 10}
	source := checkpointCollector("truncated", 5, 5)
	_, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err != nil || len(store.ingested) != 1 || store.ingested[0].Checkpoint.Offset != 5 {
		t.Fatalf("truncation run = ingested %#v, error %v", store.ingested, err)
	}
}

func TestCoordinatorRejectsCandidateWithoutTombstoneIdentity(t *testing.T) {
	store := newRecordingStore()
	scans := 0
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{Path: "missing", Scope: "missing"}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans++
		return usage.IngestBatch{Status: usage.CollectStatusComplete}, usage.CollectReport{}, nil
	}
	_, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err == nil || scans != 0 || len(store.ingested) != 0 {
		t.Fatalf("missing identity run = scans %d, ingested %#v, error %v", scans, store.ingested, err)
	}
}

func checkpointCollector(scope string, candidateSize, checkpointOffset int64) fakeCollector {
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{
		Path: scope + ".jsonl", Scope: scope, Identity: testIdentity(scope), Size: candidateSize,
	}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		checkpoint := usage.CollectorCheckpoint{Offset: checkpointOffset}
		return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint}, usage.CollectReport{}, nil
	}
	return source
}
