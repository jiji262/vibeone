package codex

import (
	"fmt"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type codexPagedFinalInput struct {
	candidate    base.Candidate
	snapshot     snapshot
	previousRoot string
	result       pagedParseResult
	writer       *codexPageWriter
}

func (collector *Collector) emitPagedFinal(input codexPagedFinalInput) error {
	input.result.state.RawRootID = rootID(input.result.hash)
	if input.result.state.RawGeneration == 0 {
		input.result.state.RawGeneration = 1
	}
	checkpoint, err := finalizePagedCheckpoint(input.candidate, input.result.state,
		input.result.hash, input.snapshot.index.CompleteBytes)
	if err != nil {
		return err
	}
	session := sessionFact(input.snapshot.index.Header, input.result.state, input.candidate.Path)
	// facts-only:解析阶段没有留 raw 段(parsePagedRange 的 retainRaw 同一开关),
	// 收尾不得构建 manifest——空 segments 配全长 TotalBytes 必然校验失败。
	// 只发 session + checkpoint,与 claude 侧 emitClaudePagedFinal 同构。
	if !usage.RetainRawEvidence || input.snapshot.index.Partial {
		batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
			Sessions: []usage.Session{session}, Checkpoint: &checkpoint}
		report := usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1,
			Deduplicated: input.writer.duplicates, Skipped: input.writer.skipped,
			Warnings: input.writer.warnings}
		return input.writer.emit(batch, report)
	}
	root := rawRootArtifact(rawRootArtifactInput{candidatePath: input.candidate.Path,
		rootID: input.result.state.RawRootID, size: input.snapshot.index.CompleteBytes,
		capturedAt: input.candidate.ModifiedAt.UTC()})
	observation := stableRawSessionObservation(input.candidate.Scope, session, root)
	manifest, err := collector.buildRawManifest(codexRawManifestInput{candidate: input.candidate,
		result: input.result, root: root, observationID: observation.ID,
		previousRoot: input.previousRoot})
	if err != nil {
		return err
	}
	if err := input.writer.prepublishManifestSegments(&manifest); err != nil {
		return err
	}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session},
		Artifacts: []usage.Artifact{root}, ArtifactManifests: []usage.ArtifactManifest{manifest},
		Observations: []usage.Observation{observation}, Checkpoint: &checkpoint}
	report := usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1,
		Deduplicated: input.writer.duplicates, Skipped: input.writer.skipped,
		Warnings: input.writer.warnings}
	return input.writer.emit(batch, report)
}

type codexRawManifestInput struct {
	candidate     base.Candidate
	result        pagedParseResult
	root          usage.Artifact
	observationID string
	previousRoot  string
}

func (collector *Collector) buildRawManifest(input codexRawManifestInput) (usage.ArtifactManifest, error) {
	manifest := usage.ArtifactManifest{RootID: input.root.ID,
		StreamID: rawStreamID(input.candidate.Scope), Generation: input.result.state.RawGeneration,
		ObservationID: input.observationID, PreviousRootID: input.previousRoot,
		ReusePrefix: input.result.reusePrefix, TotalBytes: input.root.SizeBytes,
		Segments: append([]usage.ArtifactSegment(nil), input.result.segments...)}
	if err := usage.ValidateArtifactManifest(manifest); err != nil {
		return usage.ArtifactManifest{}, fmt.Errorf("build Codex raw manifest: %w", err)
	}
	return manifest, nil
}

func stableRawSessionObservation(scope string, session usage.Session, artifact usage.Artifact) usage.Observation {
	return usage.Observation{ID: stableRawObservation(scope), SourceID: usage.SourceCodex,
		SubjectType: usage.LineSubjectSession, SubjectID: session.ID, Kind: "raw_jsonl",
		ObservedAt: artifact.CapturedAt, CaptureLevel: session.CaptureLevel, ArtifactID: artifact.ID}
}
