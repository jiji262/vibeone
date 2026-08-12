package codex

import (
	"context"
	"path/filepath"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

// RawAppendInput carries one complete-line delta to the durable manifest planner.
type RawAppendInput struct {
	PreviousRootID string
	Root           usage.Artifact
	StreamID       string
	Generation     uint64
	ObservationID  string
	Delta          []byte
	Lines          []usage.ArtifactLineOwnership
}

type lineAppendPlanner interface {
	PlanCodexRawAppend(context.Context, RawAppendInput) (usage.ArtifactManifest, error)
}

// RawAppendPlannerFunc adapts the production store without coupling collector packages.
type RawAppendPlannerFunc func(context.Context, RawAppendInput) (usage.ArtifactManifest, error)

func (planner RawAppendPlannerFunc) PlanCodexRawAppend(ctx context.Context, input RawAppendInput) (usage.ArtifactManifest, error) {
	return planner(ctx, input)
}

// NewPersistent creates the production collector with durable metadata and raw append planning.
func NewPersistent(repository base.DiscoveryIndexRepository, planner RawAppendPlannerFunc) *Collector {
	collector := NewWithDiscoveryIndex(repository)
	if planner != nil {
		collector.appendPlanner = planner
	}
	return collector
}

func rawStreamID(sessionID string) string {
	return stableID("raw-stream", usage.SourceCodex, sessionID)
}

func stableRawObservation(sessionID string) string {
	return stableID("observation", usage.SourceCodex, "session", sessionID, "raw_jsonl")
}

func rawRootArtifact(candidatePath, rootID string, size int64, capturedAt time.Time) usage.Artifact {
	return usage.Artifact{ID: rootID, SourceID: usage.SourceCodex, MediaType: "application/x-ndjson",
		Filename: filepath.Base(candidatePath), SizeBytes: size, CapturedAt: capturedAt,
		CaptureLevel: usage.CaptureLevelSessionOnly}
}
