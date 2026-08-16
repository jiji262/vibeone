package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/collector/codex"

	"cursor/internal/usage/usagetest"
)

type historyDuplicateStore struct {
	batches []usage.IngestBatch
}

func (store *historyDuplicateStore) Ingest(_ context.Context, batch usage.IngestBatch) error {
	store.batches = append(store.batches, batch)
	return nil
}

func (*historyDuplicateStore) LoadCheckpoint(
	context.Context, string, string,
) (usage.CollectorCheckpoint, bool, error) {
	return usage.CollectorCheckpoint{}, false, nil
}

func (*historyDuplicateStore) IsTombstoned(context.Context, string) (bool, error) {
	return false, nil
}

func (*historyDuplicateStore) RecordCollectorOutcome(
	context.Context, usage.CollectReport, usage.SourceHealth, []usage.DataGap,
) error {
	return nil
}

func TestScannerHistoryPreservesCodexCompleteDuplicateSelection(t *testing.T) {
	usagetest.WithRawEvidence(t)
	now := time.Date(2026, 8, 12, 12, 0, 0, 0, time.UTC)
	home := materializeCodexDuplicateHistory(t, now)
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "empty"))
	settings := usage.DefaultSettings()
	settings.Sources.Codex.Roots = []string{home}
	store := &historyDuplicateStore{}
	free := uint64(1 << 30)
	scanner := mustScanner(t, ScannerConfig{
		Settings: &fixedSettings{settings: settings},
		Coordinator: CollectorCoordinator{Store: store,
			BackfillSpaceGuard: testSpaceGuard(&free)},
		Collectors: []collector.Collector{codex.New()}, IndexRebuilder: &recordingRebuilder{},
		Now: func() time.Time { return now },
	})
	_, err := scanner.Scan(context.Background(), agent.ScanJob{
		Request: usage.ScanRequest{Mode: usage.ScanModeScan}, Metadata: agent.ScanMetadata{
			Trigger: agent.TriggerScheduled, History: agent.HistoryRecent, BackfillDays: 90,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rawArtifacts := rawSessionArtifacts(store.batches)
	if len(rawArtifacts) != 1 {
		t.Fatalf("raw session artifacts = %d, want only complete archive", len(rawArtifacts))
	}
	archive := filepath.Join(home, "archived_sessions", "rollout-duplicate.jsonl")
	archiveInfo, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	if rawArtifacts[0].SizeBytes != archiveInfo.Size() {
		t.Fatalf("selected artifact bytes = %d, want archive bytes %d",
			rawArtifacts[0].SizeBytes, archiveInfo.Size())
	}
}

func materializeCodexDuplicateHistory(t *testing.T, now time.Time) string {
	t.Helper()
	home := t.TempDir()
	for _, relative := range []string{
		filepath.Join("sessions", "rollout-duplicate.jsonl"),
		filepath.Join("archived_sessions", "rollout-duplicate.jsonl"),
	} {
		source := filepath.Join("..", "testdata", "codex", "duplicate", relative)
		content, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(home, relative)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			t.Fatal(err)
		}
		modifiedAt := now
		if filepath.Base(filepath.Dir(target)) == "archived_sessions" {
			modifiedAt = now.Add(-time.Hour)
		}
		if err := os.Chtimes(target, modifiedAt, modifiedAt); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func rawSessionArtifacts(batches []usage.IngestBatch) []usage.Artifact {
	artifacts := make(map[string]usage.Artifact)
	var rawIDs []string
	for _, batch := range batches {
		for _, artifact := range batch.Artifacts {
			artifacts[artifact.ID] = artifact
		}
		for _, observation := range batch.Observations {
			if observation.Kind == "raw_jsonl" && observation.SubjectType == "session" {
				rawIDs = append(rawIDs, observation.ArtifactID)
			}
		}
	}
	result := make([]usage.Artifact, 0, len(rawIDs))
	for _, id := range rawIDs {
		if artifact, found := artifacts[id]; found {
			result = append(result, artifact)
		}
	}
	return result
}
