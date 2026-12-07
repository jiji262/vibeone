package claude

import (
	"context"
	"path/filepath"
	"sync"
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
	assertDeferredPlanningMetadata(t, metadata, fullReads)
	prepared, err := instance.PrepareScan(context.Background(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	assertPreparedPlanningMetadata(t, prepared, fullReads)
	assertFrozenCandidateMetadata(t, metadata, prepared)
}

func assertDeferredPlanningMetadata(t *testing.T, metadata usagecollector.Candidate, fullReads int) {
	t.Helper()
	if fullReads != 0 || metadata.FileID == "" || metadata.ChangeToken == "" {
		t.Fatalf("metadata discovery reads/id/token = %d/%q/%q", fullReads, metadata.FileID, metadata.ChangeToken)
	}
	if metadata.Identity != "" || metadata.Scope != "" || metadata.Fingerprint.HeadSHA256 != "" {
		t.Fatalf("metadata candidate was eagerly prepared: %#v", metadata)
	}
}

func assertPreparedPlanningMetadata(t *testing.T, prepared usagecollector.Candidate, fullReads int) {
	t.Helper()
	if fullReads != 1 || prepared.Identity == "" || prepared.Scope != "planned" ||
		prepared.Fingerprint.HeadSHA256 == "" {
		t.Fatalf("prepared candidate/read count = %#v/%d", prepared, fullReads)
	}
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
	// 每个 inspection 写两次:完成即早写(中断恢复用)+ 批量 commit 内的正确性锚点。
	if upserts := repository.upsertCount(); upserts != 2 {
		t.Fatalf("persistent inspection upserts = %d, want 2 (early + commit)", upserts)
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

func TestPrepareScanRestagesPersistentInspectionWithoutActiveGeneration(t *testing.T) {
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "interrupted.jsonl"), usageLine("interrupted-request", 5))
	repository := newMemoryDiscoveryIndex()
	first := newPlanningCollector(t, repository)
	firstCandidate := discoverPlanningCandidates(t, first, root)[0]
	source, found := first.discoveredSource(firstCandidate)
	if !found {
		t.Fatal("discovered source is missing")
	}
	planned, err := first.loadInspectionPlan(context.Background(), firstCandidate, source)
	if err != nil || planned.commit == nil {
		t.Fatalf("stage interrupted inspection = %#v/%v", planned.commit, err)
	}
	if err := repository.AbortRecordStages(context.Background(), []usagecollector.DiscoveryRecordStage{
		planned.commit.Stage,
	}); err != nil {
		t.Fatal(err)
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
	if err != nil || fullReads != 1 {
		t.Fatalf("recovered preparation/read count = %#v/%d/%v", prepared, fullReads, err)
	}
	batch, _, err := second.Scan(context.Background(), prepared, usagecollector.Cursor{})
	if err != nil || len(batch.Requests) != 1 {
		t.Fatalf("recovered scan requests = %#v/%v", batch.Requests, err)
	}
}

func TestPrepareScanRunReportsProgressForClaudeCandidates(t *testing.T) {
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "one.jsonl"), usageLine("req-one", 3))
	writeJSONL(t, filepath.Join(root, "projects", "p", "two.jsonl"), usageLine("req-two", 4))
	repository := newMemoryDiscoveryIndex()
	instance := newPlanningCollector(t, repository)
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 2 {
		t.Fatalf("planning discovery = %#v/%v", candidates, err)
	}

	var mu sync.Mutex
	var updates []usagecollector.PrepareProgress
	ctx := usagecollector.WithPrepareProgress(context.Background(), func(progress usagecollector.PrepareProgress) {
		mu.Lock()
		updates = append(updates, progress)
		mu.Unlock()
	})
	if err := instance.PrepareScanRun(ctx, candidates); err != nil {
		t.Fatal(err)
	}
	if len(updates) == 0 {
		t.Fatal("expected prepare progress updates for Claude PrepareScanRun")
	}
	last := updates[len(updates)-1]
	if last.Prepared != len(candidates) || last.Staged != len(candidates) {
		t.Fatalf("last prepare progress = %+v, want prepared=staged=%d", last, len(candidates))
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

// planCandidates 用多个 worker 并发预检,内存版索引与 ephemeralDiscoveryRecords
// 一样必须自带互斥,否则 Upsert 并发写 map 会以 fatal error 打死整个测试二进制。
type memoryDiscoveryIndex struct {
	mu          sync.Mutex
	entries     map[usagecollector.DiscoveryIndexMetadata]usagecollector.DiscoveryIndexEntry
	upserts     int
	invalidates int
	records     *ephemeralDiscoveryRecords
}

func newMemoryDiscoveryIndex() *memoryDiscoveryIndex {
	records := resolveDiscoveryRecords(Options{}).(*ephemeralDiscoveryRecords)
	return &memoryDiscoveryIndex{
		entries: make(map[usagecollector.DiscoveryIndexMetadata]usagecollector.DiscoveryIndexEntry),
		records: records,
	}
}

func (repository *memoryDiscoveryIndex) upsertCount() int {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	return repository.upserts
}

func (repository *memoryDiscoveryIndex) Load(_ context.Context, metadata usagecollector.DiscoveryIndexMetadata) (usagecollector.DiscoveryIndexEntry, bool, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	entry, found := repository.entries[metadata]
	return entry, found, nil
}

func (repository *memoryDiscoveryIndex) Upsert(_ context.Context, entries []usagecollector.DiscoveryIndexEntry) error {
	repository.mu.Lock()
	defer repository.mu.Unlock()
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
	repository.mu.Lock()
	defer repository.mu.Unlock()
	repository.invalidates += len(keys)
	return nil
}

func (repository *memoryDiscoveryIndex) BeginRecordStage(ctx context.Context,
	metadata usagecollector.DiscoveryIndexMetadata,
) (usagecollector.DiscoveryRecordStage, error) {
	return repository.records.BeginRecordStage(ctx, metadata)
}

func (repository *memoryDiscoveryIndex) AppendRecordPage(ctx context.Context,
	stage usagecollector.DiscoveryRecordStage, records []usagecollector.DiscoveryRecord,
) error {
	return repository.records.AppendRecordPage(ctx, stage, records)
}

func (repository *memoryDiscoveryIndex) CommitRecordStages(ctx context.Context,
	commits []usagecollector.DiscoveryRecordCommit,
) error {
	if err := repository.records.CommitRecordStages(ctx, commits); err != nil {
		return err
	}
	entries := make([]usagecollector.DiscoveryIndexEntry, len(commits))
	for index := range commits {
		entries[index] = commits[index].Entry
	}
	return repository.Upsert(ctx, entries)
}

func (repository *memoryDiscoveryIndex) AbortRecordStages(ctx context.Context,
	stages []usagecollector.DiscoveryRecordStage,
) error {
	return repository.records.AbortRecordStages(ctx, stages)
}

func (repository *memoryDiscoveryIndex) HasActiveRecordGeneration(ctx context.Context,
	metadata usagecollector.DiscoveryIndexMetadata,
) (bool, error) {
	return repository.records.HasActiveRecordGeneration(ctx, metadata)
}

func (repository *memoryDiscoveryIndex) LoadWinnerPage(ctx context.Context,
	query usagecollector.DiscoveryWinnerQuery,
) ([]usagecollector.DiscoveryRecord, error) {
	return repository.records.LoadWinnerPage(ctx, query)
}

func (repository *memoryDiscoveryIndex) WinnerDigest(ctx context.Context,
	query usagecollector.DiscoveryWinnerQuery,
) (string, error) {
	return repository.records.WinnerDigest(ctx, query)
}
