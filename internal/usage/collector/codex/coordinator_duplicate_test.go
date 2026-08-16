package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"

	"cursor/internal/usage/usagetest"
)

type duplicateCoordinatorStore struct {
	batches []usage.IngestBatch
}

func (store *duplicateCoordinatorStore) Ingest(_ context.Context, batch usage.IngestBatch) error {
	store.batches = append(store.batches, batch)
	return nil
}

func (*duplicateCoordinatorStore) LoadCheckpoint(
	context.Context, string, string,
) (usage.CollectorCheckpoint, bool, error) {
	return usage.CollectorCheckpoint{}, false, nil
}

func (*duplicateCoordinatorStore) IsTombstoned(context.Context, string) (bool, error) {
	return false, nil
}

func (*duplicateCoordinatorStore) RecordCollectorOutcome(
	context.Context, usage.CollectReport, usage.SourceHealth, []usage.DataGap,
) error {
	return nil
}

func TestCoordinatorSelectsCompleteArchiveBeforeNewerLiveDuplicate(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "empty"))
	filename := "rollout-coordinator-duplicate.jsonl"
	live := filepath.Join(home, "sessions", "2026", "08", "12", filename)
	archive := filepath.Join(home, "archived_sessions", filename)
	writeRolloutFile(t, live, baseRollout("coordinator-duplicate"))
	writeRolloutFile(t, archive, baseRollout("coordinator-duplicate")+
		turnAndUsage("2026-08-12T04:01:00Z", 20, 4, 2))
	now := time.Now().UTC()
	setRolloutMtime(t, archive, now.Add(-time.Hour))
	setRolloutMtime(t, live, now)

	settings := usage.DefaultSettings()
	settings.Sources.Codex.Roots = []string{home}
	store := &duplicateCoordinatorStore{}
	coordinator := base.NewCoordinator(store, New())
	if _, err := coordinator.Run(context.Background(), settings); err != nil {
		t.Fatal(err)
	}

	var raw []usage.Observation
	for _, batch := range store.batches {
		for _, observation := range batch.Observations {
			if observation.Kind == "raw_jsonl" {
				raw = append(raw, observation)
			}
		}
	}
	if len(raw) != 1 {
		t.Fatalf("raw session observations = %d, want only complete archive", len(raw))
	}
}

func writeRolloutFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func setRolloutMtime(t *testing.T, path string, modifiedAt time.Time) {
	t.Helper()
	if err := os.Chtimes(path, modifiedAt, modifiedAt); err != nil {
		t.Fatal(err)
	}
}
