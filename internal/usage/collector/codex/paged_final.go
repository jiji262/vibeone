package codex

import (
	"context"
	"fmt"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func (collector *Collector) emitPagedFinal(ctx context.Context, candidate base.Candidate, snapshot snapshot, previousRoot string,
	result pagedParseResult, writer *codexPageWriter,
) error {
	result.state.RawRootID = rootID(result.hash)
	if result.state.RawGeneration == 0 {
		result.state.RawGeneration = 1
	}
	checkpoint, err := finalizePagedCheckpoint(candidate, result.state, result.hash, snapshot.index.CompleteBytes)
	if err != nil {
		return err
	}
	root := rawRootArtifact(candidate.Path, result.state.RawRootID, snapshot.index.CompleteBytes,
		candidate.ModifiedAt.UTC())
	session := sessionFact(snapshot.index.Header, result.state, candidate.Path)
	observation := stableRawSessionObservation(session, root)
	manifest, err := collector.buildRawManifest(ctx, candidate, result, writer.segments, root, observation.ID, previousRoot)
	if err != nil {
		return err
	}
	if err := writer.prepublishManifestSegments(&manifest); err != nil {
		return err
	}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session},
		Artifacts: []usage.Artifact{root}, ArtifactManifests: []usage.ArtifactManifest{manifest},
		Observations: []usage.Observation{observation}, Checkpoint: &checkpoint}
	report := usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1,
		Deduplicated: writer.duplicates, Skipped: writer.skipped, Warnings: writer.warnings}
	return writer.emit(batch, report)
}

func (collector *Collector) buildRawManifest(ctx context.Context, candidate base.Candidate, result pagedParseResult,
	segments []usage.ArtifactSegment, root usage.Artifact, observationID, previousRoot string,
) (usage.ArtifactManifest, error) {
	if len(result.delta) > 0 && previousRoot != "" {
		if collector.appendPlanner == nil {
			return usage.ArtifactManifest{}, fmt.Errorf("Codex raw append planner is required")
		}
		return collector.appendPlanner.PlanCodexRawAppend(ctx, RawAppendInput{
			PreviousRootID: previousRoot, Root: root, StreamID: rawStreamID(candidate.Scope),
			Generation: result.state.RawGeneration, ObservationID: observationID,
			Delta: result.delta, Lines: result.lines,
		})
	}
	manifest := usage.ArtifactManifest{RootID: root.ID,
		StreamID: rawStreamID(candidate.Scope), Generation: result.state.RawGeneration,
		ObservationID: observationID, PreviousRootID: previousRoot, TotalBytes: root.SizeBytes,
		Segments: append([]usage.ArtifactSegment(nil), segments...)}
	if err := usage.ValidateArtifactManifest(manifest); err != nil {
		return usage.ArtifactManifest{}, err
	}
	return manifest, nil
}

func stableRawSessionObservation(session usage.Session, artifact usage.Artifact) usage.Observation {
	return usage.Observation{ID: stableRawObservation(session.ID), SourceID: usage.SourceCodex,
		SubjectType: usage.LineSubjectSession, SubjectID: session.ID, Kind: "raw_jsonl",
		ObservedAt: artifact.CapturedAt, CaptureLevel: session.CaptureLevel, ArtifactID: artifact.ID}
}
