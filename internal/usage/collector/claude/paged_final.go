package claude

import (
	"context"
	"fmt"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type claudePagedFinalInput struct {
	ctx          context.Context
	candidate    base.Candidate
	setup        scanSetup
	previousRoot string
	parsed       claudePagedParse
	result       *scanResult
	writer       *claudePageWriter
}

func (collector *Collector) emitClaudePagedFinal(input claudePagedFinalInput) error {
	winner, err := collector.winnerDigest(input.ctx, input.candidate.Path, input.candidate.Size)
	if err != nil {
		return err
	}
	finalize := claudeStateFinalizeInput{state: &input.result.state, candidate: input.candidate,
		digest: input.parsed.digest, winner: winner}
	if err := finalizeClaudePagedState(finalize); err != nil {
		return err
	}
	session := claudePagedSession(input.candidate, input.result.state.Session, false)
	root := claudeRawRoot(claudeRawRootInput{path: input.candidate.Path, rootID: input.result.state.RawRootID,
		size: input.candidate.Size, capture: session.CaptureLevel})
	root.CapturedAt = input.candidate.ModifiedAt.UTC()
	observation := claudeRawSessionObservation(session, root)
	manifestInput := claudeManifestInput{ctx: input.ctx, candidate: input.candidate,
		previousRoot: input.previousRoot, parsed: input.parsed, root: root,
		observationID: observation.ID, generation: input.result.state.RawGeneration}
	manifest, err := collector.buildClaudeRawManifest(manifestInput)
	if err != nil {
		return err
	}
	if err := input.writer.prepublishManifestSegments(&manifest); err != nil {
		return err
	}
	checkpoint := collector.checkpoint(input.candidate, input.result.state)
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session},
		Artifacts: []usage.Artifact{root}, ArtifactManifests: []usage.ArtifactManifest{manifest},
		Observations: []usage.Observation{observation}, Checkpoint: &checkpoint}
	report := input.writer.report(usage.CollectStatusComplete)
	report.Imported = 1
	return input.writer.emit(batch, report)
}

type claudeManifestInput struct {
	ctx           context.Context
	candidate     base.Candidate
	previousRoot  string
	parsed        claudePagedParse
	root          usage.Artifact
	observationID string
	generation    uint64
}

func (collector *Collector) buildClaudeRawManifest(input claudeManifestInput) (usage.ArtifactManifest, error) {
	manifest := usage.ArtifactManifest{RootID: input.root.ID, StreamID: claudeRawStreamID(input.candidate.Scope),
		Generation: input.generation, ObservationID: input.observationID, PreviousRootID: input.previousRoot,
		ReusePrefix: input.parsed.reusePrefix, TotalBytes: input.root.SizeBytes,
		Segments: append([]usage.ArtifactSegment(nil), input.parsed.segments...)}
	if err := usage.ValidateArtifactManifest(manifest); err != nil {
		return usage.ArtifactManifest{}, fmt.Errorf("build Claude raw manifest: %w", err)
	}
	return manifest, nil
}

func claudeRawSessionObservation(session usage.Session, artifact usage.Artifact) usage.Observation {
	return usage.Observation{ID: claudeRawObservationID(session.ID), SourceID: usage.SourceClaude,
		SubjectType: usage.LineSubjectSession, SubjectID: session.ID, Kind: "raw_jsonl",
		ObservedAt: artifact.CapturedAt, CaptureLevel: session.CaptureLevel, ArtifactID: artifact.ID}
}
