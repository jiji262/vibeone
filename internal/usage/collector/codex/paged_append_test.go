package codex

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"cursor/internal/usage"

	"cursor/internal/usage/usagetest"
)

type recordingAppendPlanner struct {
	active      usage.ArtifactManifest
	previousAdd int64
	calls       int
}

func (planner *recordingAppendPlanner) prepare(_ context.Context,
	request usage.ArtifactAppendRequest,
) (usage.ArtifactAppendSeed, error) {
	planner.calls++
	if planner.active.RootID != request.PreviousRootID || planner.active.StreamID != request.StreamID ||
		planner.active.Generation != request.Generation || planner.active.ObservationID != request.ObservationID {
		return usage.ArtifactAppendSeed{}, fmt.Errorf("unexpected append request: %#v", request)
	}
	reusable := make([]usage.ArtifactSegment, len(planner.active.Segments))
	for index, segment := range planner.active.Segments {
		segment.Content, segment.Lines = nil, nil
		reusable[index] = segment
	}
	return usage.ArtifactAppendSeed{PreviousRootID: request.PreviousRootID,
		PreviousBytes: planner.active.TotalBytes + planner.previousAdd, Reusable: reusable}, nil
}

func TestHundredAppendsKeepGenerationObservationAndExactRoot(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home, path := writeHomeSession(t, baseRollout("hundred-appends"))
	t.Setenv("CODEX_HOME", home)
	planner := &recordingAppendPlanner{}
	collector := NewPersistent(nil, planner.prepare)
	pages, _ := scanAllPages(t, collector, usage.CollectorCheckpoint{})
	first, root, _ := capturedRawManifest(t, pages)
	planner.active = first
	cursor := checkpointFromPages(t, pages)
	observationID := first.ObservationID
	previousRoot := root.ID

	for index := 0; index < 100; index++ {
		at := time.Date(2026, 8, 9, 5, 0, index, 0, time.UTC).Format(time.RFC3339)
		appendFile(t, path, turnAndUsage(at, 1, 1, 2))
		pages, _ = scanAllPages(t, collector, cursor)
		manifest, nextRoot, _ := capturedRawManifest(t, pages)
		if manifest.Generation != 1 || manifest.ObservationID != observationID || manifest.PreviousRootID != previousRoot {
			t.Fatalf("append %d lineage = %#v", index, manifest)
		}
		planner.active = manifest
		cursor, previousRoot = checkpointFromPages(t, pages), nextRoot.ID
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if previousRoot != usage.ComputeArtifactID(content) || planner.calls != 100 {
		t.Fatalf("append root/calls = %s/%d", previousRoot, planner.calls)
	}
}

func TestSameSizeRewriteStartsNewRawGeneration(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home, path := writeHomeSession(t, baseRollout("raw-rewrite"))
	t.Setenv("CODEX_HOME", home)
	planner := &recordingAppendPlanner{}
	collector := NewPersistent(nil, planner.prepare)
	pages, _ := scanAllPages(t, collector, usage.CollectorCheckpoint{})
	first, root, _ := capturedRawManifest(t, pages)
	cursor := checkpointFromPages(t, pages)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	rewriteCodexFileSameSize(t, path, info.ModTime())
	pages, _ = scanAllPages(t, collector, cursor)
	rebuilt, _, _ := capturedRawManifest(t, pages)
	requireCodexRebuild(t, rebuilt, codexRebuildExpectation{root.ID, first.ObservationID, planner.calls})
}

func rewriteCodexFileSameSize(t *testing.T, path string, modifiedAt time.Time) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for index := range content {
		if content[index] == 'g' {
			content[index] = 'h'
			break
		}
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modifiedAt, modifiedAt); err != nil {
		t.Fatal(err)
	}
}

type codexRebuildExpectation struct {
	previousRoot string
	observation  string
	plannerCalls int
}

func requireCodexRebuild(t *testing.T, rebuilt usage.ArtifactManifest, expected codexRebuildExpectation) {
	t.Helper()
	if rebuilt.Generation != 2 || rebuilt.PreviousRootID != expected.previousRoot || rebuilt.ReusePrefix != 0 {
		t.Fatalf("rewrite manifest = %#v, planner calls=%d", rebuilt, expected.plannerCalls)
	}
	if rebuilt.ObservationID != expected.observation || expected.plannerCalls != 0 {
		t.Fatalf("rewrite manifest = %#v, planner calls=%d", rebuilt, expected.plannerCalls)
	}
}

func TestAppendSeedMismatchRebuildsFromZeroWithNewLineage(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home, path := writeHomeSession(t, baseRollout("seed-mismatch"))
	t.Setenv("CODEX_HOME", home)
	planner := &recordingAppendPlanner{}
	collector := NewPersistent(nil, planner.prepare)
	pages, _ := scanAllPages(t, collector, usage.CollectorCheckpoint{})
	first, root, _ := capturedRawManifest(t, pages)
	planner.active, planner.previousAdd = first, 1
	cursor := checkpointFromPages(t, pages)
	appendFile(t, path, turnAndUsage("2026-08-09T05:30:00Z", 1, 1, 2))
	pages, _ = scanAllPages(t, collector, cursor)
	rebuilt, _, _ := capturedRawManifest(t, pages)
	if rebuilt.Generation != 2 || rebuilt.PreviousRootID != root.ID || rebuilt.ReusePrefix != 0 {
		t.Fatalf("seed mismatch lineage = %#v", rebuilt)
	}
}

func TestPartialAppendDoesNotEmitManifestOrCheckpoint(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home, path := writeHomeSession(t, baseRollout("partial-append"))
	t.Setenv("CODEX_HOME", home)
	collector := NewPersistent(nil, nil)
	pages, _ := scanAllPages(t, collector, usage.CollectorCheckpoint{})
	cursor := checkpointFromPages(t, pages)
	appendFile(t, path, `{"timestamp":"2026-08-09T06:00:00Z"`)
	pages, _ = scanAllPages(t, collector, cursor)
	for _, page := range pages {
		if page.batch.Checkpoint != nil || len(page.batch.ArtifactManifests) != 0 {
			t.Fatalf("partial append committed raw state: %#v", page.batch)
		}
	}
}

func checkpointFromPages(t *testing.T, pages []capturedScanPage) usage.CollectorCheckpoint {
	t.Helper()
	for index := len(pages) - 1; index >= 0; index-- {
		if pages[index].batch.Checkpoint != nil {
			return *pages[index].batch.Checkpoint
		}
	}
	t.Fatal("checkpoint missing")
	return usage.CollectorCheckpoint{}
}
