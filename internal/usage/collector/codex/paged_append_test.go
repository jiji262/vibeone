package codex

import (
	"context"
	"os"
	"testing"
	"time"

	"cursor/internal/usage"
)

type recordingAppendPlanner struct {
	active usage.ArtifactManifest
	calls  int
}

func (planner *recordingAppendPlanner) plan(_ context.Context, input RawAppendInput) (usage.ArtifactManifest, error) {
	planner.calls++
	created := make([]usage.ArtifactSegment, 0)
	builder := newRawSegmentBuilder(func(segment usage.ArtifactSegment) error {
		created = append(created, segment)
		return nil
	})
	for _, line := range input.Lines {
		start := line.ByteStart - planner.active.TotalBytes
		end := start + line.ByteLength
		if err := builder.Add(input.Delta[start:end], line); err != nil {
			return usage.ArtifactManifest{}, err
		}
	}
	if err := builder.Flush(); err != nil {
		return usage.ArtifactManifest{}, err
	}
	manifest := usage.ArtifactManifest{RootID: input.Root.ID, StreamID: input.StreamID,
		Generation: input.Generation, ObservationID: input.ObservationID,
		PreviousRootID: input.PreviousRootID, ReusePrefix: len(planner.active.Segments),
		TotalBytes: input.Root.SizeBytes,
		Segments:   append(append([]usage.ArtifactSegment(nil), planner.active.Segments...), created...)}
	planner.active = manifest
	return manifest, usage.ValidateArtifactManifest(manifest)
}

func TestHundredAppendsKeepGenerationObservationAndExactRoot(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("hundred-appends"))
	t.Setenv("CODEX_HOME", home)
	planner := &recordingAppendPlanner{}
	collector := NewPersistent(nil, planner.plan)
	pages, _ := scanAllPages(t, collector, usage.DefaultSettings(), usage.CollectorCheckpoint{})
	first, root, _ := capturedRawManifest(t, pages)
	planner.active = first
	cursor := checkpointFromPages(t, pages)
	observationID := first.ObservationID
	previousRoot := root.ID

	for index := 0; index < 100; index++ {
		at := time.Date(2026, 8, 9, 5, 0, index, 0, time.UTC).Format(time.RFC3339)
		appendFile(t, path, turnAndUsage(at, 1, 1, 2))
		pages, _ = scanAllPages(t, collector, usage.DefaultSettings(), cursor)
		manifest, nextRoot, _ := capturedRawManifest(t, pages)
		if manifest.Generation != 1 || manifest.ObservationID != observationID || manifest.PreviousRootID != previousRoot {
			t.Fatalf("append %d lineage = %#v", index, manifest)
		}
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
	home, path := writeHomeSession(t, baseRollout("raw-rewrite"))
	t.Setenv("CODEX_HOME", home)
	planner := &recordingAppendPlanner{}
	collector := NewPersistent(nil, planner.plan)
	pages, _ := scanAllPages(t, collector, usage.DefaultSettings(), usage.CollectorCheckpoint{})
	first, root, _ := capturedRawManifest(t, pages)
	cursor := checkpointFromPages(t, pages)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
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
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	pages, _ = scanAllPages(t, collector, usage.DefaultSettings(), cursor)
	rebuilt, _, _ := capturedRawManifest(t, pages)
	if rebuilt.Generation != 2 || rebuilt.PreviousRootID != root.ID || rebuilt.ReusePrefix != 0 ||
		rebuilt.ObservationID != first.ObservationID || planner.calls != 0 {
		t.Fatalf("rewrite manifest = %#v, planner calls=%d", rebuilt, planner.calls)
	}
}

func TestPartialAppendDoesNotEmitManifestOrCheckpoint(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("partial-append"))
	t.Setenv("CODEX_HOME", home)
	collector := NewPersistent(nil, nil)
	pages, _ := scanAllPages(t, collector, usage.DefaultSettings(), usage.CollectorCheckpoint{})
	cursor := checkpointFromPages(t, pages)
	appendFile(t, path, `{"timestamp":"2026-08-09T06:00:00Z"`)
	pages, _ = scanAllPages(t, collector, usage.DefaultSettings(), cursor)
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
