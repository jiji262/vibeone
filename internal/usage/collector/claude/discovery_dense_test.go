package claude

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
	"cursor/internal/usage/store"
)

const denseClaudeRecordCount = 400_000

func TestDenseClaudeDiscoveryUsesPagedDurableWinners(t *testing.T) {
	root, path := writeDenseClaudeUsage(t, denseClaudeRecordCount)
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repository := store.NewDiscoveryIndexRepository(database)
	instance := newDurableDiscoveryCollector(t, root, repository)
	candidate := discoverPlanningCandidates(t, instance, root)[0]
	before := retainedClaudeHeap()
	if err := instance.PrepareScanRun(context.Background(), []base.Candidate{candidate}); err != nil {
		t.Fatal(err)
	}
	after := retainedClaudeHeap()
	if after > before && after-before > 64<<20 {
		t.Fatalf("retained heap growth = %d bytes, want <= 64 MiB", after-before)
	}
	if got := countClaudeWinners(t, claudeWinnerCountInput{repository, path, candidate.Size}); got != denseClaudeRecordCount {
		t.Fatalf("durable winner count = %d, want %d", got, denseClaudeRecordCount)
	}
}

func TestClaudeDiscoveryRestartReusesDurableWinnersWithoutInspection(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "restart-durable.jsonl")
	writeJSONL(t, path, usageLine("durable-restart", 7))
	databasePath := filepath.Join(t.TempDir(), "usage.db")
	firstStore, err := store.Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	firstRepository := store.NewDiscoveryIndexRepository(firstStore)
	first := newDurableDiscoveryCollector(t, root, firstRepository)
	firstCandidate := discoverPlanningCandidates(t, first, root)[0]
	if err := first.PrepareScanRun(context.Background(), []base.Candidate{firstCandidate}); err != nil {
		t.Fatal(err)
	}
	if err := firstStore.Close(); err != nil {
		t.Fatal(err)
	}

	secondStore, err := store.Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer secondStore.Close()
	secondRepository := store.NewDiscoveryIndexRepository(secondStore)
	second := newDurableDiscoveryCollector(t, root, secondRepository)
	fullReads := 0
	second.observeInspection = func(_ string, full bool) {
		if full {
			fullReads++
		}
	}
	secondCandidate := discoverPlanningCandidates(t, second, root)[0]
	if err := second.PrepareScanRun(context.Background(), []base.Candidate{secondCandidate}); err != nil {
		t.Fatal(err)
	}
	if fullReads != 0 {
		t.Fatalf("restart performed %d full inspections", fullReads)
	}
	if got := countClaudeWinners(t, claudeWinnerCountInput{secondRepository, path, secondCandidate.Size}); got != 1 {
		t.Fatalf("restart winner count = %d, want 1", got)
	}
}

func TestClaudeDiscoveryRestartRestagesEarlyInspectionWithoutMatchingActiveGeneration(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "interrupted-durable.jsonl")
	writeJSONL(t, path, usageLine("durable-first", 3))
	databasePath := filepath.Join(t.TempDir(), "usage.db")
	firstStore, err := store.Open(ctx, databasePath)
	if err != nil {
		t.Fatal(err)
	}
	firstRepository := store.NewDiscoveryIndexRepository(firstStore)
	first := newDurableDiscoveryCollector(t, root, firstRepository)
	firstCandidate := discoverPlanningCandidates(t, first, root)[0]
	if err := first.PrepareScanRun(ctx, []base.Candidate{firstCandidate}); err != nil {
		t.Fatal(err)
	}

	appendFile(t, path, usageLine("durable-second", 5)+"\n")
	interruptedCandidate := discoverPlanningCandidates(t, first, root)[0]
	source, found := first.discoveredSource(interruptedCandidate)
	if !found {
		t.Fatal("appended Claude source is missing")
	}
	planned, err := first.loadInspectionPlan(ctx, interruptedCandidate, source)
	if err != nil || planned.commit == nil {
		t.Fatalf("stage interrupted durable inspection = %#v/%v", planned.commit, err)
	}
	if _, found, err := firstRepository.Load(ctx, discoveryMetadata(interruptedCandidate)); err != nil || !found {
		t.Fatalf("early durable inspection found/error = %t/%v", found, err)
	}
	if active, err := firstRepository.HasActiveRecordGeneration(ctx, discoveryMetadata(firstCandidate)); err != nil || !active {
		t.Fatalf("old durable generation active/error = %t/%v", active, err)
	}
	if active, err := firstRepository.HasActiveRecordGeneration(ctx, discoveryMetadata(interruptedCandidate)); err != nil || active {
		t.Fatalf("interrupted durable generation active/error = %t/%v", active, err)
	}
	if err := firstStore.Close(); err != nil {
		t.Fatal(err)
	}

	secondStore, err := store.Open(ctx, databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer secondStore.Close()
	secondRepository := store.NewDiscoveryIndexRepository(secondStore)
	second := newDurableDiscoveryCollector(t, root, secondRepository)
	secondCandidate := discoverPlanningCandidates(t, second, root)[0]
	if _, found, err := secondRepository.Load(ctx, discoveryMetadata(secondCandidate)); err != nil || !found {
		t.Fatalf("restarted durable inspection found/error = %t/%v", found, err)
	}
	if active, err := secondRepository.HasActiveRecordGeneration(ctx, discoveryMetadata(secondCandidate)); err != nil || active {
		t.Fatalf("restarted interrupted generation active/error = %t/%v", active, err)
	}
	fullReads := 0
	second.observeInspection = func(_ string, full bool) {
		if full {
			fullReads++
		}
	}
	if err := second.PrepareScanRun(ctx, []base.Candidate{secondCandidate}); err != nil {
		t.Fatal(err)
	}
	if fullReads != 1 {
		t.Fatalf("recovery full inspections = %d, want 1", fullReads)
	}
	if active, err := secondRepository.HasActiveRecordGeneration(ctx, discoveryMetadata(secondCandidate)); err != nil || !active {
		t.Fatalf("recovered durable generation active/error = %t/%v", active, err)
	}
	if got := countClaudeWinners(t, claudeWinnerCountInput{secondRepository, path, secondCandidate.Size}); got != 2 {
		t.Fatalf("recovered winner count = %d, want 2", got)
	}
	prepared, found := second.preparedCandidate(secondCandidate)
	if !found {
		t.Fatal("recovered Claude candidate is not prepared")
	}
	batch, _, err := second.Scan(ctx, prepared, base.Cursor{})
	if err != nil || len(batch.Requests) != 2 {
		t.Fatalf("recovered durable requests = %#v/%v", batch.Requests, err)
	}
	inputs := make(map[string]int64, len(batch.Requests))
	for _, request := range batch.Requests {
		inputs[request.NativeID] = value(request.TokenUsage.InputNonCached)
	}
	if inputs["durable-first"] != 3 || inputs["durable-second"] != 5 {
		t.Fatalf("recovered durable request inputs = %#v", inputs)
	}
}

func newDurableDiscoveryCollector(t *testing.T, root string,
	repository *store.DiscoveryIndexRepository,
) *Collector {
	t.Helper()
	return New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{},
		DesktopDataDirs: []string{}, DiscoveryIndex: repository, DiscoveryRecords: repository,
		Now: func() time.Time { return testTime(9) }})
}

func writeDenseClaudeUsage(t *testing.T, count int) (string, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "projects", "dense", "dense.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	writer := bufio.NewWriterSize(file, 1<<20)
	padding := "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
	for index := 0; index < count; index++ {
		_, err = fmt.Fprintf(writer, `{"type":"assistant","timestamp":"2026-08-09T01:00:01Z",`+
			`"uuid":"dense-%06d","padding":"%s","message":{"model":"claude-test",`+
			`"usage":{"input_tokens":%d,"output_tokens":1}}}`+"\n", index, padding, index%97+1)
		if err != nil {
			break
		}
	}
	if flushErr := writer.Flush(); err == nil {
		err = flushErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() < 65<<20 {
		t.Fatalf("dense fixture size/error = %d/%v, want >= 65 MiB", info.Size(), err)
	}
	return root, path
}

type claudeWinnerCountInput struct {
	repository base.DiscoveryRecordRepository
	path       string
	endOffset  int64
}

func countClaudeWinners(t *testing.T, input claudeWinnerCountInput) int {
	t.Helper()
	query := base.DiscoveryWinnerQuery{DiscoveryIndexScope: base.DiscoveryIndexScope{
		SourceID: usage.SourceClaude, IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion,
	}, Path: input.path, EndOffset: input.endOffset, Limit: base.MaxDiscoveryWinnerPage}
	total := 0
	for {
		page, err := input.repository.LoadWinnerPage(context.Background(), query)
		if err != nil {
			t.Fatal(err)
		}
		total += len(page)
		if len(page) < query.Limit {
			return total
		}
		query.AfterLine = page[len(page)-1].LineNumber
	}
}

func retainedClaudeHeap() uint64 {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}
