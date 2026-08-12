//go:build !windows

package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

func TestDiscoverRejectsRootWithSymlinkAncestor(t *testing.T) {
	target := t.TempDir()
	realRoot := filepath.Join(target, "root")
	writeJSONL(t, filepath.Join(realRoot, "projects", "p", "ancestor.jsonl"), validUserLine)
	link := filepath.Join(t.TempDir(), "linked-parent")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if candidates := discoverWithRoots(t, []string{filepath.Join(link, "root")}); len(candidates) != 0 {
		t.Fatalf("symlink-ancestor candidates = %#v, want none", candidates)
	}
}

func TestDiscoverDiagnosticsDrainAlongsideHealthyCandidates(t *testing.T) {
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "healthy.jsonl"), validUserLine)
	target := filepath.Join(t.TempDir(), "outside.jsonl")
	writeJSONL(t, target, validUserLine)
	linked := filepath.Join(root, "projects", "p", "linked.jsonl")
	if err := os.Symlink(target, linked); err != nil {
		t.Fatal(err)
	}
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	candidates, err := instance.Discover(context.Background(), settings)
	if err == nil {
		candidates = prepareDiscoveredCandidates(t, instance, candidates)
	}
	if err != nil || len(candidates) != 1 || candidates[0].Scope != "healthy" {
		t.Fatalf("healthy discovery = %#v/%v", candidates, err)
	}
	diagnostics := instance.TakeDiscoveryDiagnostics()
	if len(diagnostics) != 1 || diagnostics[0].Candidate.Path != linked || !errors.Is(diagnostics[0].Err, errUnsafeFile) {
		t.Fatalf("discovery diagnostics = %#v", diagnostics)
	}
	if again := instance.TakeDiscoveryDiagnostics(); len(again) != 0 {
		t.Fatalf("diagnostics were not drained: %#v", again)
	}
}

func TestDiscoverFallsBackToSameNativeAfterInspectFailure(t *testing.T) {
	base := t.TempDir()
	healthyRoot := filepath.Join(base, "healthy")
	failedRoot := filepath.Join(base, "failed")
	healthy := filepath.Join(healthyRoot, "projects", "p", "same-fallback.jsonl")
	failed := filepath.Join(failedRoot, "projects", "p", "same-fallback.jsonl")
	writeJSONL(t, healthy, validUserLine)
	writeJSONL(t, failed, validUserLine, validAssistantLine)
	if err := os.Chmod(failed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(failed, 0o600) })
	candidates := discoverWithRoots(t, []string{failedRoot, healthyRoot})
	if len(candidates) != 1 || candidates[0].Path != healthy {
		t.Fatalf("same-native inspect fallback = %#v", candidates)
	}
}

func TestScanRejectsIntermediateDirectorySwapToSymlink(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "swap-parent.jsonl")
	writeJSONL(t, path, validUserLine)
	instance, candidates := discoverInstance(t, []string{root})
	original := filepath.Join(root, "original-projects")
	if err := os.Rename(filepath.Join(root, "projects"), original); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "external-projects")
	if err := os.MkdirAll(filepath.Join(external, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(original, "p", "swap-parent.jsonl"), filepath.Join(external, "p", "swap-parent.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(root, "projects")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{}); !errors.Is(err, errUnsafeFile) {
		t.Fatalf("Scan directory swap error = %v, want errUnsafeFile", err)
	}
}

func TestUnchangedScanStillRejectsIntermediateSymlinkSwap(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "unchanged-swap.jsonl")
	writeJSONL(t, path, validUserLine)
	instance, candidates := discoverInstance(t, []string{root})
	first, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(root, "original-projects")
	if err := os.Rename(filepath.Join(root, "projects"), original); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "external-projects", "p")
	if err := os.MkdirAll(external, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(original, "p", "unchanged-swap.jsonl"), filepath.Join(external, "unchanged-swap.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(external), filepath.Join(root, "projects")); err != nil {
		t.Fatal(err)
	}
	_, _, err = instance.Scan(context.Background(), candidates[0], *first.Checkpoint)
	if !errors.Is(err, errUnsafeFile) {
		t.Fatalf("unchanged Scan directory swap error = %v, want errUnsafeFile", err)
	}
}

func TestScanStreamsSnapshotAboveRawEvidenceLimit(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "large.jsonl")
	writeLargeSparseJSONL(t, path, usageLine("large-security", 3))
	instance, candidates := discoverInstance(t, []string{root})
	batch, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 1 || len(batch.Artifacts) != 0 || len(batch.Observations) != 0 {
		t.Fatalf("large secure streaming batch = %#v", batch)
	}
}
