package claude

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

type requestInput struct {
	sessionID string
	nativeID  string
	model     string
	at        time.Time
	tokens    usage.TokenUsage
}

type eventInput struct {
	nativeID string
	sequence int64
	record   rawRecord
	at       time.Time
	hasTime  bool
}

type batchInput struct {
	candidate usagecollector.Candidate
	source    snapshot
	result    scanResult
	partial   bool
}

type sessionInput struct {
	nativeID string
	state    sessionProgress
	capture  usage.CaptureLevel
	partial  bool
}

type observationsInput struct {
	sessionID  string
	requests   []usage.LogicalRequest
	artifactID string
	at         time.Time
}

type observationInput struct {
	subjectType string
	subjectID   string
	artifactID  string
	at          time.Time
}

func makeRequest(input requestInput) usage.LogicalRequest {
	return usage.LogicalRequest{
		ID: stableID("request", input.nativeID), SessionID: usage.CanonicalSessionID(usage.SourceClaude, input.sessionID),
		SourceID: usage.SourceClaude, NativeID: input.nativeID, Model: input.model, Status: "completed",
		CaptureLevel: usage.CaptureLevelRequestInferred, StartedAt: input.at, EndedAt: input.at, TokenUsage: input.tokens,
	}
}

func makeEvent(input eventInput) *usage.Event {
	_, timing := timingRole(input.record.Type)
	if !timing || !input.hasTime {
		return nil
	}
	return &usage.Event{
		ID:        stableID("event", input.nativeID, strconv.FormatInt(input.sequence, 10), input.record.Type),
		SessionID: usage.CanonicalSessionID(usage.SourceClaude, input.nativeID), Sequence: input.sequence,
		Type: input.record.Type, At: input.at, CaptureLevel: usage.CaptureLevelSessionOnly,
	}
}

func (collector *Collector) makeBatch(input batchInput) usage.IngestBatch {
	progress := input.result.state.Session
	if progress.StartedAt.IsZero() {
		progress.StartedAt, progress.EndedAt = input.candidate.ModifiedAt.UTC(), input.candidate.ModifiedAt.UTC()
	}
	capture := progress.captureLevel()
	session := makeSession(sessionInput{nativeID: input.candidate.Scope, state: progress, capture: capture, partial: input.partial})
	for index := range input.result.requests {
		input.result.requests[index].Device, input.result.requests[index].Terminal = progress.Device, progress.Terminal
	}
	batch := usage.IngestBatch{
		Status: usage.CollectStatusComplete, Sessions: []usage.Session{session},
		Requests: input.result.requests, Events: input.result.events,
	}
	if input.source.rawRetained {
		artifact := makeArtifact(input.candidate, input.source, usage.CaptureLevelSessionOnly)
		batch.Artifacts = []usage.Artifact{artifact}
		observationSpec := observationsInput{
			sessionID: session.ID, requests: input.result.requests,
			artifactID: artifact.ID, at: input.candidate.ModifiedAt,
		}
		batch.Observations = makeObservations(observationSpec)
	}
	if input.partial {
		batch.Status = usage.CollectStatusPartial
		return batch
	}
	checkpoint := collector.checkpoint(input.candidate, input.result.state)
	batch.Checkpoint = &checkpoint
	return batch
}

func makeSession(input sessionInput) usage.Session {
	status := "completed"
	if input.partial {
		status = "partial"
	}
	return usage.Session{
		ID: usage.CanonicalSessionID(usage.SourceClaude, input.nativeID), SourceID: usage.SourceClaude,
		NativeID: input.nativeID, Project: input.state.Project, WorkingDir: input.state.WorkingDir,
		Device: input.state.Device, Terminal: input.state.Terminal, MessageCount: input.state.MessageCount,
		UserMessageCount: input.state.UserMessageCount, ActiveSeconds: input.state.activeSeconds(),
		PrimaryModel: input.state.PrimaryModel, Models: append([]string(nil), input.state.Models...), Status: status,
		CaptureLevel: input.capture, StartedAt: input.state.StartedAt, EndedAt: input.state.EndedAt,
		TokenUsage: input.state.TokenUsage,
	}
}

func makeArtifact(candidate usagecollector.Candidate, source snapshot, capture usage.CaptureLevel) usage.Artifact {
	return usage.Artifact{
		ID: source.artifactID, SourceID: usage.SourceClaude, MediaType: "application/x-ndjson",
		Filename: candidate.Path, SizeBytes: candidate.Size,
		CapturedAt: candidate.ModifiedAt.UTC(), CaptureLevel: capture, Content: source.content,
	}
}

func makeObservations(input observationsInput) []usage.Observation {
	first := observationInput{subjectType: "session", subjectID: input.sessionID, artifactID: input.artifactID, at: input.at}
	observations := []usage.Observation{rawObservation(first)}
	for _, request := range input.requests {
		next := observationInput{subjectType: "request", subjectID: request.ID, artifactID: input.artifactID, at: input.at}
		observations = append(observations, rawObservation(next))
	}
	return observations
}

func rawObservation(input observationInput) usage.Observation {
	return usage.Observation{
		ID: stableID("observation", input.subjectType, input.subjectID, input.artifactID), SourceID: usage.SourceClaude,
		SubjectType: input.subjectType, SubjectID: input.subjectID, Kind: "raw_jsonl",
		ObservedAt: input.at.UTC(), CaptureLevel: usage.CaptureLevelSessionOnly, ArtifactID: input.artifactID,
	}
}

func (collector *Collector) checkpoint(candidate usagecollector.Candidate, state checkpointState) usage.CollectorCheckpoint {
	return usage.CollectorCheckpoint{
		CollectorID: usage.SourceClaude, Scope: candidate.Scope, Cursor: encodeState(state),
		Path: candidate.Path, Offset: candidate.Size, TailHash: candidate.Fingerprint.TailSHA256,
		UpdatedAt: collector.options.Now().UTC(),
	}
}

func stableID(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil))
}
