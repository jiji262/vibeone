package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

func TestLargeCandidateParticipatesInWinnerIndex(t *testing.T) {
	root := t.TempDir()
	large := filepath.Join(root, "projects", "p", "large-winner.jsonl")
	writeLargeSparseJSONL(t, large, usageLine("shared-resource-uuid", 100))
	healthyPath := filepath.Join(root, "projects", "p", "healthy-winner.jsonl")
	writeJSONL(t, healthyPath, usageLine("shared-resource-uuid", 5))
	instance, candidates := discoverInstance(t, []string{root})
	candidates = prepareDiscoveredCandidates(t, instance, candidates)
	largeBatch, _, err := instance.Scan(context.Background(), candidateByScope(t, candidates, "large-winner"), usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(largeBatch.Requests) != 1 || value(largeBatch.Requests[0].TokenUsage.InputNonCached) != 100 {
		t.Fatalf("large winner request = %#v", largeBatch.Requests)
	}
	healthy, report, err := instance.Scan(context.Background(), candidateByScope(t, candidates, "healthy-winner"), usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(healthy.Requests) != 0 || report.Deduplicated != 1 {
		t.Fatalf("small duplicate batch/report = %#v/%#v", healthy.Requests, report)
	}
}

func TestSameNativeIDSelectsLargestStreamingCandidate(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "projects", "p", "same-resource.jsonl")
	writeLargeSparseJSONL(t, project, usageLine("project-request", 100))
	transcript := filepath.Join(root, "transcripts", "same-resource.jsonl")
	writeJSONL(t, transcript, usageLine("transcript-request", 4))
	instance, candidates := discoverInstance(t, []string{root})
	if len(candidates) != 1 || candidates[0].Path != project {
		t.Fatalf("same-native largest selection = %#v", candidates)
	}
	batch, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 1 || batch.Requests[0].NativeID != "project-request" {
		t.Fatalf("same-native large requests = %#v", batch.Requests)
	}
}

func TestRepeatedDiscoveryReusesStableFullInspection(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "cached.jsonl")
	writeJSONL(t, path, usageLine("cached-uuid", 2))
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	fullReads := 0
	instance.observeInspection = func(_ string, full bool) {
		if full {
			fullReads++
		}
	}
	for range 2 {
		candidates, err := instance.Discover(context.Background(), settings)
		if err != nil {
			t.Fatal(err)
		}
		prepareDiscoveredCandidate(t, instance, candidates[0])
	}
	if fullReads != 1 {
		t.Fatalf("stable discovery full reads = %d, want 1", fullReads)
	}
	appendFile(t, path, usageLine("cached-append", 1)+"\n")
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	prepareDiscoveredCandidate(t, instance, candidates[0])
	if fullReads != 2 {
		t.Fatalf("changed discovery full reads = %d, want 2", fullReads)
	}
}

func TestRepeatedDiscoveryDetectsRewriteWithRestoredMtime(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "rewritten.jsonl")
	before := paddedRewriteContent(usageLine("cached-before", 2))
	after := paddedRewriteContent(usageLine("cached-after!", 9))
	if len(before) != len(after) {
		t.Fatalf("rewrite fixture sizes differ: %d/%d", len(before), len(after))
	}
	if int64(len(before)) <= 2*fingerprintTailBytes {
		t.Fatalf("rewrite fixture is not larger than both fingerprint windows: %d", len(before))
	}
	writeJSONL(t, path)
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	_, err := instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	rewriteWithRestoredMtime(t, path, after)

	second, err := instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	batch, _, err := instance.Scan(context.Background(), second[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 1 || batch.Requests[0].NativeID != "cached-after!" {
		t.Fatalf("rewritten requests = %#v", batch.Requests)
	}
	if diagnostics := instance.TakeDiscoveryDiagnostics(); len(diagnostics) != 0 {
		t.Fatalf("rewrite diagnostics = %#v", diagnostics)
	}
}

func TestScanRejectsRewriteAfterDiscoveryWithRestoredMtime(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "scan-rewrite.jsonl")
	before := paddedRewriteContent(usageLine("scan-before", 2))
	after := paddedRewriteContent(usageLine("scan-after!", 9))
	writeJSONL(t, path)
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	instance, candidates := discoverInstance(t, []string{root})
	batch, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil || batch.Checkpoint == nil {
		t.Fatalf("initial scan checkpoint/error = %#v/%v", batch.Checkpoint, err)
	}
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	candidates, err = instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	rewriteWithRestoredMtime(t, path, after)
	if _, _, err := instance.Scan(context.Background(), candidates[0], *batch.Checkpoint); err == nil {
		t.Fatal("post-discovery rewrite used the unchanged checkpoint shortcut")
	}
}

func TestRepeatedDiscoveryKeepsUnchangedLargeFileFast(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "large-cached.jsonl")
	writeJSONL(t, path, usageLine("large-cached", 2))
	const sparseSize int64 = maxClaudeRawArtifactBytes + 1
	if err := os.Truncate(path, sparseSize); err != nil {
		t.Skipf("sparse fixture unavailable: %v", err)
	}
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	fullReads := 0
	instance.observeInspection = func(_ string, full bool) {
		if full {
			fullReads++
		}
	}
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	prepareDiscoveredCandidate(t, instance, candidates[0])
	started := time.Now()
	candidates, err = instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	prepareDiscoveredCandidate(t, instance, candidates[0])
	if elapsed := time.Since(started); elapsed >= 10*time.Second {
		t.Fatalf("unchanged large discovery took %s, want <10s", elapsed)
	}
	if fullReads != 1 {
		t.Fatalf("unchanged large discovery full reads = %d, want 1", fullReads)
	}
}

func TestMalformedWarningCardinalityIsBounded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "warning-limit.jsonl")
	lines := make([]string, maxClaudeWarnings*4)
	for index := range lines {
		lines[index] = "x"
	}
	writeJSONL(t, path, lines...)
	instance, candidates := discoverInstance(t, []string{root})
	_, report, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if report.Skipped != len(lines) || len(report.Warnings) > maxClaudeWarnings {
		t.Fatalf("warning bounds = skipped %d warnings %d", report.Skipped, len(report.Warnings))
	}
	if !strings.Contains(report.Warnings[len(report.Warnings)-1], "suppressed") {
		t.Fatalf("warning summary = %#v", report.Warnings)
	}
}
