package claude

import (
	"context"
	"errors"
	"path/filepath"

	"cursor/internal/usage"
)

// ErrRawAppendRequiresRebuild asks the collector to rebuild a complete manifest.
var ErrRawAppendRequiresRebuild = errors.New("Claude raw append requires full rebuild")

type rawAppendPlanner interface {
	PrepareClaudeRawAppend(context.Context, usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error)
}

// RawAppendPlannerFunc keeps the Claude collector independent from store.
type RawAppendPlannerFunc func(context.Context, usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error)

func (planner RawAppendPlannerFunc) PrepareClaudeRawAppend(
	ctx context.Context, request usage.ArtifactAppendRequest,
) (usage.ArtifactAppendSeed, error) {
	return planner(ctx, request)
}

func claudeRawStreamID(sessionID string) string {
	return stableID("raw-stream", usage.SourceClaude, sessionID)
}

func claudeRawObservationID(sessionID string) string {
	return stableID("observation", usage.SourceClaude, "session", sessionID, "raw_jsonl")
}

type claudeRawRootInput struct {
	path, rootID string
	size         int64
	capture      usage.CaptureLevel
}

func claudeRawRoot(input claudeRawRootInput) usage.Artifact {
	return usage.Artifact{ID: input.rootID, SourceID: usage.SourceClaude, MediaType: "application/x-ndjson",
		Filename: filepath.Base(input.path), SizeBytes: input.size, CaptureLevel: input.capture}
}
