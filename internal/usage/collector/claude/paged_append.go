package claude

import (
	"context"
	"errors"
	"fmt"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type claudeAppendSegments struct {
	builder     *claudeSegmentBuilder
	reusable    []usage.ArtifactSegment
	tailContent []byte
	tailLines   []usage.ArtifactLineOwnership
	decided     bool
}

func newClaudeAppendSegments(builder *claudeSegmentBuilder,
	seed usage.ArtifactAppendSeed,
) *claudeAppendSegments {
	return &claudeAppendSegments{builder: builder,
		reusable:    append([]usage.ArtifactSegment(nil), seed.Reusable...),
		tailContent: append([]byte(nil), seed.TailContent...),
		tailLines:   append([]usage.ArtifactLineOwnership(nil), seed.TailLines...)}
}

func (segments *claudeAppendSegments) Add(line []byte, owner usage.ArtifactLineOwnership) error {
	if !segments.decided {
		if err := segments.decide(owner, int64(len(line))); err != nil {
			return err
		}
	}
	return segments.builder.Add(line, owner)
}

func (segments *claudeAppendSegments) Finish() ([]usage.ArtifactSegment, int, error) {
	if err := segments.builder.Flush(); err != nil {
		return nil, 0, err
	}
	created := append([]usage.ArtifactSegment(nil), segments.builder.segments...)
	result := append(append([]usage.ArtifactSegment(nil), segments.reusable...), created...)
	return result, len(segments.reusable), nil
}

func (segments *claudeAppendSegments) decide(next usage.ArtifactLineOwnership, nextBytes int64) error {
	segments.decided = true
	if len(segments.tailContent) == 0 || len(segments.tailLines) == 0 || len(segments.reusable) == 0 {
		return nil
	}
	last := segments.reusable[len(segments.reusable)-1]
	if !sameClaudeOwner(segments.tailLines[0], next) || last.ByteLength+nextBytes > usage.ArtifactSegmentTargetBytes {
		return nil
	}
	segments.reusable = segments.reusable[:len(segments.reusable)-1]
	return segments.builder.Seed(segments.tailContent, segments.tailLines)
}

func (collector *Collector) prepareClaudeAppendSeed(ctx context.Context, candidate base.Candidate,
	state checkpointState,
) (usage.ArtifactAppendSeed, error) {
	if collector.appendPlanner == nil || state.RawRootID == "" || state.RawGeneration == 0 {
		return usage.ArtifactAppendSeed{}, ErrRawAppendRequiresRebuild
	}
	sessionID := usage.CanonicalSessionID(usage.SourceClaude, candidate.Scope)
	request := usage.ArtifactAppendRequest{PreviousRootID: state.RawRootID,
		StreamID: claudeRawStreamID(candidate.Scope), Generation: state.RawGeneration,
		ObservationID: claudeRawObservationID(sessionID)}
	seed, err := collector.appendPlanner.PrepareClaudeRawAppend(ctx, request)
	if err != nil {
		return usage.ArtifactAppendSeed{}, errors.Join(ErrRawAppendRequiresRebuild, err)
	}
	if seed.PreviousRootID != request.PreviousRootID || seed.PreviousBytes < 0 {
		return usage.ArtifactAppendSeed{}, fmt.Errorf("%w: invalid append seed", ErrRawAppendRequiresRebuild)
	}
	return seed, nil
}
