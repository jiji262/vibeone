package codex

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

// ErrRawAppendRequiresRebuild asks the collector to rebuild a complete manifest.
var ErrRawAppendRequiresRebuild = errors.New("Codex raw append requires full rebuild")

type lineAppendPlanner interface {
	PrepareCodexRawAppend(context.Context, usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error)
}

// RawAppendPlannerFunc adapts the production store without coupling collector packages.
type RawAppendPlannerFunc func(context.Context, usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error)

func (planner RawAppendPlannerFunc) PrepareCodexRawAppend(
	ctx context.Context, request usage.ArtifactAppendRequest,
) (usage.ArtifactAppendSeed, error) {
	return planner(ctx, request)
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

type rawRootArtifactInput struct {
	candidatePath string
	rootID        string
	size          int64
	capturedAt    time.Time
}

func rawRootArtifact(input rawRootArtifactInput) usage.Artifact {
	return usage.Artifact{ID: input.rootID, SourceID: usage.SourceCodex, MediaType: "application/x-ndjson",
		Filename: filepath.Base(input.candidatePath), SizeBytes: input.size, CapturedAt: input.capturedAt,
		CaptureLevel: usage.CaptureLevelSessionOnly}
}
