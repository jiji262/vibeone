package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

const maxLargeScanAllocationBytes = 48 << 20

type cancelAfterChecksContext struct {
	context.Context
	remaining int
}

func (ctx *cancelAfterChecksContext) Err() error {
	ctx.remaining--
	if ctx.remaining <= 0 {
		return context.Canceled
	}
	return nil
}

type mutateDuringReadContext struct {
	context.Context
	checks int
	at     int
	mutate func() error
	err    error
}

func (ctx *mutateDuringReadContext) Err() error {
	ctx.checks++
	at := ctx.at
	if at == 0 {
		at = 3
	}
	if ctx.checks == at {
		ctx.err = ctx.mutate()
	}
	return nil
}

func TestLargeSparseSnapshotStreamsFactsWithoutPhantomEvidence(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "facts")
	batch, report, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Sessions) != 1 || len(batch.Requests) != 2 || len(batch.Events) != 2 {
		t.Fatalf("large structured facts = %d/%d/%d", len(batch.Sessions), len(batch.Requests), len(batch.Events))
	}
	if len(batch.Artifacts) != 0 || len(batch.Observations) != 0 {
		t.Fatalf("large raw evidence metadata = %d/%d", len(batch.Artifacts), len(batch.Observations))
	}
	for _, event := range batch.Events {
		if event.ArtifactID != "" {
			t.Fatalf("large event references omitted artifact %q", event.ArtifactID)
		}
	}
	if batch.Checkpoint == nil || batch.Checkpoint.Offset != candidate.Size || report.Status != usage.CollectStatusComplete {
		t.Fatalf("large checkpoint/report = %#v/%#v", batch.Checkpoint, report)
	}
	if !warningsContain(report.Warnings, "raw JSONL evidence omitted") {
		t.Fatalf("large evidence warning = %#v", report.Warnings)
	}
	if err := usage.ValidateIngestBatch(batch); err != nil {
		t.Fatal(err)
	}
	unchanged, report, err := instance.Scan(context.Background(), candidate, *batch.Checkpoint)
	// 幂等重扫的状态与 checkpoint 完全一致 → 零写入,不再回写 checkpoint。
	if err != nil || len(unchanged.Sessions) != 0 || report.Skipped != 1 || unchanged.Checkpoint != nil {
		t.Fatalf("large idempotent scan = %#v/%#v/%v", unchanged, report, err)
	}
}

func TestLargeStreamingAppendUsesCheckpoint(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "append")
	first, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("first large scan checkpoint/error = %#v/%v", first.Checkpoint, err)
	}
	appendFile(t, candidate.Path, usageLine("append-new", 7)+"\n")
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{largeFixtureRoot(candidate.Path)}
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("large append discovery = %#v/%v", candidates, err)
	}
	batch, _, err := instance.Scan(context.Background(), candidates[0], *first.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 1 || batch.Requests[0].NativeID != "append-new" {
		t.Fatalf("large append requests = %#v", batch.Requests)
	}
	if batch.Checkpoint == nil || batch.Checkpoint.Offset != candidates[0].Size {
		t.Fatalf("large append checkpoint = %#v", batch.Checkpoint)
	}
}

func TestLargeWhitespaceTailStaysPartialUntilNewline(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "whitespace-tail.jsonl")
	writeLargeSparseJSONL(t, path, usageLine("whitespace-first", 2))
	appendFile(t, path, "   ")
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("whitespace discovery = %#v/%v", candidates, err)
	}
	partial, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if partial.Status != usage.CollectStatusPartial || partial.Checkpoint != nil {
		t.Fatalf("whitespace tail batch = %q/%#v", partial.Status, partial.Checkpoint)
	}
	appendFile(t, path, "\n"+usageLine("whitespace-next", 4)+"\n")
	candidates, err = instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("completed whitespace discovery = %#v/%v", candidates, err)
	}
	complete, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil || complete.Status != usage.CollectStatusComplete || complete.Checkpoint == nil {
		t.Fatalf("completed whitespace scan = %q/%#v/%v", complete.Status, complete.Checkpoint, err)
	}
}

func TestLargeDiscoveryHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "discover-cancel.jsonl")
	writeLargeSparseJSONL(t, path, usageLine("discover-cancel", 2))
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 4}
	if _, err := instance.Discover(ctx, settings); !errors.Is(err, context.Canceled) {
		t.Fatalf("large discovery cancellation error = %v", err)
	}
}

func TestLargeStreamingScanHonorsCancellation(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "cancel")
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 4}
	if _, _, err := instance.Scan(ctx, candidate, usagecollector.Cursor{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("large cancellation error = %v", err)
	}
}

func TestLargeStreamingScanRejectsConcurrentRewrite(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "rewrite")
	candidate = prepareDiscoveredCandidate(t, instance, candidate)
	ctx := &mutateDuringReadContext{Context: context.Background()}
	ctx.mutate = func() error {
		file, err := os.OpenFile(candidate.Path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = file.WriteAt([]byte{'x'}, maxClaudeRawArtifactBytes/2)
		return err
	}
	_, _, err := instance.Scan(ctx, candidate, usagecollector.Cursor{})
	if ctx.err != nil {
		t.Fatal(ctx.err)
	}
	if err == nil || !strings.Contains(err.Error(), "content changed") {
		t.Fatalf("large concurrent rewrite error = %v", err)
	}
}

func TestLargeStreamingScanRejectsSymlinkSwap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires optional Windows privilege")
	}
	instance, candidate := largeStreamingFixture(t, "symlink")
	target := filepath.Join(t.TempDir(), "target.jsonl")
	writeLargeSparseJSONL(t, target, usageLine("symlink-target", 9))
	if err := os.Remove(candidate.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, candidate.Path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{}); !errors.Is(err, errUnsafeFile) {
		t.Fatalf("large symlink swap error = %v", err)
	}
}

func TestLargeStreamingScanAllocationIsBounded(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "allocation")
	candidate = prepareDiscoveredCandidate(t, instance, candidate)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	batch, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	runtime.ReadMemStats(&after)
	if err != nil || len(batch.Requests) != 2 {
		t.Fatalf("large allocation scan = %d requests, %v", len(batch.Requests), err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > maxLargeScanAllocationBytes {
		t.Fatalf("large scan allocated %d bytes, want <= %d", allocated, maxLargeScanAllocationBytes)
	}
}

func TestLargeDiscoveryAllocationIsBounded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "discovery-allocation.jsonl")
	writeLargeSparseJSONL(t, path, usageLine("discovery-allocation", 2))
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	candidates, err := instance.Discover(context.Background(), settings)
	runtime.ReadMemStats(&after)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("large allocation discovery = %d candidates, %v", len(candidates), err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > maxLargeScanAllocationBytes {
		t.Fatalf("large discovery allocated %d bytes, want <= %d", allocated, maxLargeScanAllocationBytes)
	}
}

func largeStreamingFixture(t *testing.T, name string) (*Collector, usagecollector.Candidate) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", name+".jsonl")
	writeLargeSparseJSONL(t, path, usageLine(name+"-first", 2), usageLine(name+"-last", 5))
	instance, candidates := discoverInstance(t, []string{root})
	if len(candidates) != 1 || candidates[0].Size <= maxClaudeRawArtifactBytes {
		t.Fatalf("large candidates = %#v", candidates)
	}
	return instance, candidates[0]
}

func largeFixtureRoot(path string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(path)))
}

func warningsContain(warnings []string, fragment string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, fragment) {
			return true
		}
	}
	return false
}
