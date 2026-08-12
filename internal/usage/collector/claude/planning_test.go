package claude

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

func TestDiscoverDefersInspectionUntilPrepareScan(t *testing.T) {
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "planned.jsonl"), usageLine("planned-request", 3))
	instance := newPlanningCollector(t, nil)
	fullReads := 0
	instance.observeInspection = func(_ string, full bool) {
		if full {
			fullReads++
		}
	}
	candidates := discoverPlanningCandidates(t, instance, root)
	metadata := candidates[0]
	if fullReads != 0 || metadata.FileID == "" || metadata.ChangeToken == "" {
		t.Fatalf("metadata discovery reads/id/token = %d/%q/%q", fullReads, metadata.FileID, metadata.ChangeToken)
	}
	if metadata.Identity != "" || metadata.Scope != "" || metadata.Fingerprint.HeadSHA256 != "" {
		t.Fatalf("metadata candidate was eagerly prepared: %#v", metadata)
	}
	prepared, err := instance.PrepareScan(context.Background(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	if fullReads != 1 || prepared.Identity == "" || prepared.Scope != "planned" || prepared.Fingerprint.HeadSHA256 == "" {
		t.Fatalf("prepared candidate/read count = %#v/%d", prepared, fullReads)
	}
	assertFrozenCandidateMetadata(t, metadata, prepared)
}

func TestPrepareScanReusesPersistentInspectionAfterRestart(t *testing.T) {
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "restart.jsonl"), usageLine("restart-request", 4))
	repository := newMemoryDiscoveryIndex()
	first := newPlanningCollector(t, repository)
	firstCandidate := discoverPlanningCandidates(t, first, root)[0]
	if _, err := first.PrepareScan(context.Background(), firstCandidate); err != nil {
		t.Fatal(err)
	}
	if repository.upserts != 1 {
		t.Fatalf("persistent inspection upserts = %d", repository.upserts)
	}
	second := newPlanningCollector(t, repository)
	fullReads := 0
	second.observeInspection = func(_ string, full bool) {
		if full {
			fullReads++
		}
	}
	secondCandidate := discoverPlanningCandidates(t, second, root)[0]
	prepared, err := second.PrepareScan(context.Background(), secondCandidate)
	if err != nil || fullReads != 0 || prepared.Scope != "restart" {
		t.Fatalf("restart prepared/read count = %#v/%d/%v", prepared, fullReads, err)
	}
	batch, _, err := second.Scan(context.Background(), prepared, usagecollector.Cursor{})
	if err != nil || len(batch.Requests) != 1 {
		t.Fatalf("restart cached scan = %#v/%v", batch.Requests, err)
	}
}

func assertFrozenCandidateMetadata(t *testing.T, discovered, prepared usagecollector.Candidate) {
	t.Helper()
	if prepared.Path != discovered.Path || prepared.FileID != discovered.FileID ||
		prepared.ChangeToken != discovered.ChangeToken || prepared.Size != discovered.Size ||
		!prepared.ModifiedAt.Equal(discovered.ModifiedAt) || prepared.ParserVersion != discovered.ParserVersion {
		t.Fatalf("PrepareScan changed frozen metadata: before=%#v after=%#v", discovered, prepared)
	}
}

func newPlanningCollector(t *testing.T, repository usagecollector.DiscoveryIndexRepository) *Collector {
	t.Helper()
	return New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{},
		DesktopDataDirs: []string{}, DiscoveryIndex: repository, Now: func() time.Time { return testTime(9) }})
}

func discoverPlanningCandidates(t *testing.T, instance *Collector, root string) []usagecollector.Candidate {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("planning discovery = %#v/%v", candidates, err)
	}
	return candidates
}

func prepareDiscoveredCandidate(
	t *testing.T, instance *Collector, candidate usagecollector.Candidate,
) usagecollector.Candidate {
	t.Helper()
	prepared, err := instance.PrepareScan(context.Background(), candidate)
	if err != nil {
		t.Fatal(err)
	}
	return prepared
}

func prepareDiscoveredCandidates(
	t *testing.T, instance *Collector, candidates []usagecollector.Candidate,
) []usagecollector.Candidate {
	t.Helper()
	prepared := make([]usagecollector.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		prepared = append(prepared, prepareDiscoveredCandidate(t, instance, candidate))
	}
	return prepared
}

type memoryDiscoveryIndex struct {
	entries     map[usagecollector.DiscoveryIndexMetadata]usagecollector.DiscoveryIndexEntry
	upserts     int
	invalidates int
}

func newMemoryDiscoveryIndex() *memoryDiscoveryIndex {
	return &memoryDiscoveryIndex{entries: make(map[usagecollector.DiscoveryIndexMetadata]usagecollector.DiscoveryIndexEntry)}
}

func (repository *memoryDiscoveryIndex) Load(_ context.Context, metadata usagecollector.DiscoveryIndexMetadata) (usagecollector.DiscoveryIndexEntry, bool, error) {
	entry, found := repository.entries[metadata]
	return entry, found, nil
}

func (repository *memoryDiscoveryIndex) Upsert(_ context.Context, entries []usagecollector.DiscoveryIndexEntry) error {
	for _, entry := range entries {
		entry.PayloadChecksum = usagecollector.DiscoveryPayloadChecksum(entry.Payload)
		repository.entries[entry.Metadata] = entry
		repository.upserts++
	}
	return nil
}

func (repository *memoryDiscoveryIndex) Prune(_ context.Context, _ usagecollector.DiscoveryIndexScope, _ []string) error {
	return nil
}

func (repository *memoryDiscoveryIndex) Invalidate(_ context.Context, keys []usagecollector.DiscoveryIndexKey) error {
	repository.invalidates += len(keys)
	return nil
}
