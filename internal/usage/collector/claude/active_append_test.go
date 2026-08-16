package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

func TestDiscoverFreezesLargePrefixDuringActiveAppend(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "active.jsonl")
	writeLargeSparseJSONL(t, path, usageLine("active-first", 2), usageLine("active-last", 3))
	initial := fileSize(t, path)
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	ctx := &mutateDuringReadContext{Context: context.Background()}
	ctx.mutate = func() error { return appendContent(path, usageLine("active-next", 5)+"\n") }
	candidates, err := instance.Discover(ctx, settings)
	if ctx.err != nil {
		t.Fatal(ctx.err)
	}
	if err != nil || len(candidates) != 1 || candidates[0].Size != initial {
		t.Fatalf("active discovery = %#v/%v, initial size %d", candidates, err, initial)
	}
	first, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil || len(first.Requests) != 2 || first.Checkpoint == nil {
		t.Fatalf("frozen prefix scan = %d requests/%#v/%v", len(first.Requests), first.Checkpoint, err)
	}
	candidates, err = instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 1 || candidates[0].Size <= initial {
		t.Fatalf("appended discovery = %#v/%v", candidates, err)
	}
	next, _, err := instance.Scan(context.Background(), candidates[0], *first.Checkpoint)
	if err != nil || len(next.Requests) != 1 || next.Requests[0].NativeID != "active-next" {
		t.Fatalf("appended prefix requests = %#v/%v", next.Requests, err)
	}
}

func TestUnchangedLargeScanRejectsPrefixRewriteWithGrowth(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "prefix-rewrite")
	first, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("initial prefix checkpoint/error = %#v/%v", first.Checkpoint, err)
	}
	file, err := os.OpenFile(candidate.Path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteAt([]byte{'x'}, maxClaudeRawArtifactBytes/2)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := appendContent(candidate.Path, usageLine("prefix-growth", 8)+"\n"); err != nil {
		t.Fatal(err)
	}
	_, _, err = instance.Scan(context.Background(), candidate, *first.Checkpoint)
	if err == nil || !strings.Contains(err.Error(), "content changed") {
		t.Fatalf("rewritten grown prefix error = %v", err)
	}
}

func TestUnchangedLargeScanAcceptsAppendOnlyGrowth(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "prefix-append")
	first, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("initial append checkpoint/error = %#v/%v", first.Checkpoint, err)
	}
	if err := appendContent(candidate.Path, usageLine("future-prefix", 5)+"\n"); err != nil {
		t.Fatal(err)
	}
	batch, report, err := instance.Scan(context.Background(), candidate, *first.Checkpoint)
	// 状态与存量 checkpoint 一致的跳过是零写入的:不回写 checkpoint。
	if err != nil || report.Skipped != 1 || batch.Checkpoint != nil {
		t.Fatalf("append-only fixed prefix = %#v/%#v/%v", batch.Checkpoint, report, err)
	}
}

func TestUnchangedLargePrefixVerificationHonorsCancellation(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "prefix-cancel")
	first, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("initial cancel checkpoint/error = %#v/%v", first.Checkpoint, err)
	}
	if err := appendContent(candidate.Path, "\n"); err != nil {
		t.Fatal(err)
	}
	ctx := &cancelAfterChecksContext{Context: context.Background(), remaining: 2}
	if _, _, err := instance.Scan(ctx, candidate, *first.Checkpoint); !errors.Is(err, context.Canceled) {
		t.Fatalf("prefix verification cancellation = %v", err)
	}
}

func TestUnchangedLargeScanRejectsRewriteBehindPrefixReader(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "behind-reader")
	first, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("initial behind-reader checkpoint/error = %#v/%v", first.Checkpoint, err)
	}
	if err := appendContent(candidate.Path, "\n"); err != nil {
		t.Fatal(err)
	}
	ctx := &mutateDuringReadContext{Context: context.Background()}
	ctx.mutate = func() error {
		file, err := os.OpenFile(candidate.Path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = file.WriteAt([]byte{'X'}, 0)
		return err
	}
	_, _, err = instance.Scan(ctx, candidate, *first.Checkpoint)
	if ctx.err != nil {
		t.Fatal(ctx.err)
	}
	if err == nil {
		t.Fatal("behind-reader prefix rewrite was accepted")
	}
}

func TestUnchangedLargeScanRejectsReplacementDuringPrefixRead(t *testing.T) {
	if testing.Short() {
		t.Skip("large replacement race fixture")
	}
	instance, candidate := largeStreamingFixture(t, "replace-reader")
	first, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("initial replacement checkpoint/error = %#v/%v", first.Checkpoint, err)
	}
	if err := appendContent(candidate.Path, "\n"); err != nil {
		t.Fatal(err)
	}
	ctx := &mutateDuringReadContext{Context: context.Background()}
	ctx.mutate = func() error {
		if err := os.Rename(candidate.Path, candidate.Path+".old"); err != nil {
			return err
		}
		return os.WriteFile(candidate.Path, []byte("replacement\n"), 0o600)
	}
	_, _, err = instance.Scan(ctx, candidate, *first.Checkpoint)
	if ctx.err != nil {
		t.Skipf("platform cannot replace an open file: %v", ctx.err)
	}
	if err == nil {
		t.Fatal("replacement during prefix read was accepted")
	}
}

func TestUnchangedScanRejectsRewriteBeforeFinalPathOpen(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "stable-window.jsonl")
	writeJSONL(t, path, usageLine("stable-window", 2))
	instance, candidates := discoverInstance(t, []string{root})
	first, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("initial stable checkpoint/error = %#v/%v", first.Checkpoint, err)
	}
	ctx := &mutateDuringReadContext{Context: context.Background(), at: 2}
	ctx.mutate = func() error {
		file, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = file.WriteAt([]byte{'X'}, 0)
		return err
	}
	_, _, err = instance.Scan(ctx, candidates[0], *first.Checkpoint)
	if ctx.err != nil {
		t.Fatal(ctx.err)
	}
	if err == nil {
		t.Fatal("rewrite before final path open was accepted")
	}
}

func appendContent(path, content string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(content)
	return err
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}
