package codex

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func sessionFact(header sessionHeader, state scanState, path string) usage.Session {
	models := append([]string(nil), state.Models...)
	sort.Strings(models)
	capture := usage.CaptureLevelSessionOnly
	if state.TurnGroups > 0 {
		capture = usage.CaptureLevelRequestInferred
	}
	parentNative := firstNonempty(header.ForkedFromID, header.ParentThreadID)
	result := usage.Session{
		ID: usage.CanonicalSessionID(usage.SourceCodex, header.SessionID), SourceID: usage.SourceCodex,
		NativeID: header.SessionID, Project: header.Project, WorkingDir: header.WorkingDir,
		Device: header.Device, Terminal: header.Terminal, MessageCount: state.MessageCount,
		UserMessageCount: state.UserMessages, ActiveSeconds: state.activeSeconds(),
		Models: models, Status: sessionStatus(path), CaptureLevel: capture,
		StartedAt: millisTime(state.StartedAtMS), EndedAt: millisTime(state.EndedAtMS), TokenUsage: sessionTokenUsage(state),
	}
	if len(models) > 0 {
		result.PrimaryModel = models[0]
	}
	if parentNative != "" {
		result.ParentID = usage.CanonicalSessionID(usage.SourceCodex, parentNative)
	}
	return result
}

func sessionTokenUsage(state scanState) usage.TokenUsage {
	if state.UsageRecords == 0 {
		return usage.TokenUsage{}
	}
	return state.Totals.usage()
}

func addRawEvidence(batch *usage.IngestBatch, candidate base.Candidate, session usage.Session, content []byte) {
	artifactID := usage.ComputeArtifactID(content)
	captured := candidate.ModifiedAt.UTC()
	batch.Artifacts = []usage.Artifact{{
		ID: artifactID, SourceID: usage.SourceCodex, MediaType: "application/x-ndjson",
		Filename: filepath.Base(candidate.Path), SizeBytes: int64(len(content)), CapturedAt: captured,
		CaptureLevel: usage.CaptureLevelSessionOnly, Content: content,
	}}
	batch.Observations = append(batch.Observations, rawObservation("session", session.ID, artifactID, captured, session.CaptureLevel))
	batch.Events = append(batch.Events, rawEvent(session.ID, "", artifactID, session.EndedAt, session.CaptureLevel))
	for _, request := range batch.Requests {
		batch.Observations = append(batch.Observations, rawObservation("request", request.ID, artifactID, captured, request.CaptureLevel))
		batch.Events = append(batch.Events, rawEvent(request.SessionID, request.ID, artifactID, request.EndedAt, request.CaptureLevel))
	}
}

func rawObservation(subjectType, subjectID, artifactID string, at time.Time, capture usage.CaptureLevel) usage.Observation {
	return usage.Observation{
		ID: stableID("observation", subjectType, subjectID, artifactID), SourceID: usage.SourceCodex,
		SubjectType: subjectType, SubjectID: subjectID, Kind: "raw_jsonl", ObservedAt: at,
		CaptureLevel: capture, ArtifactID: artifactID,
	}
}

func rawEvent(sessionID, requestID, artifactID string, at time.Time, capture usage.CaptureLevel) usage.Event {
	return usage.Event{
		ID: stableID("event", sessionID, requestID, artifactID), SessionID: sessionID,
		RequestID: requestID, Sequence: boolSequence(requestID != ""), Type: "raw_jsonl",
		At: at, CaptureLevel: capture, ArtifactID: artifactID,
	}
}

func boolSequence(request bool) int64 {
	if request {
		return 1
	}
	return 0
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func millisTime(value int64) time.Time {
	if value == 0 {
		return time.Time{}
	}
	return time.UnixMilli(value).UTC()
}

func sessionStatus(path string) string {
	for _, element := range strings.Split(filepath.ToSlash(path), "/") {
		if element == "archived_sessions" {
			return "completed"
		}
	}
	return "active"
}
