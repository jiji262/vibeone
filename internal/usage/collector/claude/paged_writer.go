package claude

import (
	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

const maxClaudeChunkPage = 16

type claudePageWriter struct {
	emit      base.ScanPageEmitter
	candidate base.Candidate
	state     *checkpointState
	seeded    bool
	requests  []usage.LogicalRequest
	events    []usage.Event
	chunks    []usage.Artifact
	segments  []usage.ArtifactSegment
	deduped   int
	skipped   int
	warnings  []string
}

func (writer *claudePageWriter) takeFacts(result *scanResult) (string, error) {
	requestOwner := ""
	for index := range result.requests {
		result.requests[index].Device = writer.state.Session.Device
		result.requests[index].Terminal = writer.state.Session.Terminal
		requestOwner = result.requests[index].ID
	}
	incoming := len(result.requests) + len(result.events)
	if len(writer.requests)+len(writer.events) > 0 &&
		len(writer.requests)+len(writer.events)+incoming > base.MaxScanPageFacts {
		if err := writer.flushFacts(); err != nil {
			return "", err
		}
	}
	writer.requests = append(writer.requests, result.requests...)
	writer.events = append(writer.events, result.events...)
	result.requests, result.events = nil, nil
	if len(writer.requests)+len(writer.events) == base.MaxScanPageFacts {
		return requestOwner, writer.flushFacts()
	}
	return requestOwner, nil
}

func (writer *claudePageWriter) flushFacts() error {
	if len(writer.requests) == 0 && len(writer.events) == 0 {
		return nil
	}
	if err := writer.emitSessionSeed(); err != nil {
		return err
	}
	requests := append([]usage.LogicalRequest(nil), writer.requests...)
	events := append([]usage.Event(nil), writer.events...)
	writer.requests, writer.events = nil, nil
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Requests: requests, Events: events}
	report := usage.CollectReport{Status: usage.CollectStatusComplete, Imported: len(requests)}
	return writer.emit(batch, report)
}

func (writer *claudePageWriter) emitSessionSeed() error {
	if writer.seeded {
		return nil
	}
	writer.seeded = true
	session := claudePagedSession(writer.candidate, writer.state.Session, false)
	return writer.emit(usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{session}}, usage.CollectReport{Status: usage.CollectStatusComplete})
}

func (writer *claudePageWriter) publishSegment(segment usage.ArtifactSegment) error {
	writer.chunks = append(writer.chunks, usage.Artifact{ID: segment.ID, SourceID: usage.SourceClaude,
		MediaType: "application/x-ndjson", SizeBytes: segment.ByteLength,
		CapturedAt: writer.candidate.ModifiedAt, CaptureLevel: usage.CaptureLevelSessionOnly,
		Content: append([]byte(nil), segment.Content...)})
	if len(writer.chunks) >= maxClaudeChunkPage {
		return writer.flushChunks()
	}
	return nil
}

func (writer *claudePageWriter) flushChunks() error {
	if len(writer.chunks) == 0 {
		return nil
	}
	chunks := append([]usage.Artifact(nil), writer.chunks...)
	writer.chunks = nil
	return writer.emit(usage.IngestBatch{Status: usage.CollectStatusComplete, Artifacts: chunks},
		usage.CollectReport{Status: usage.CollectStatusComplete})
}

func (writer *claudePageWriter) flushIntermediate() error {
	if err := writer.flushFacts(); err != nil {
		return err
	}
	return writer.flushChunks()
}

func (writer *claudePageWriter) emitPartial() error {
	if err := writer.flushFacts(); err != nil {
		return err
	}
	session := claudePagedSession(writer.candidate, writer.state.Session, true)
	batch := usage.IngestBatch{Status: usage.CollectStatusPartial, Sessions: []usage.Session{session}}
	report := writer.report(usage.CollectStatusPartial)
	report.Recoverable = true
	report.Action = "wait for Claude to finish the JSONL tail and scan again"
	return writer.emit(batch, report)
}

func (writer *claudePageWriter) prepublishManifestSegments(manifest *usage.ArtifactManifest) error {
	for index := range manifest.Segments {
		segment := &manifest.Segments[index]
		if segment.Content == nil {
			continue
		}
		if err := writer.publishSegment(*segment); err != nil {
			return err
		}
		segment.Content, segment.Lines = nil, nil
	}
	return writer.flushChunks()
}

func (writer *claudePageWriter) report(status usage.CollectStatus) usage.CollectReport {
	return usage.CollectReport{Status: status, Deduplicated: writer.deduped,
		Skipped: writer.skipped, Warnings: append([]string(nil), writer.warnings...)}
}

func claudePagedSession(candidate base.Candidate, progress sessionProgress, partial bool) usage.Session {
	if progress.StartedAt.IsZero() {
		progress.StartedAt, progress.EndedAt = candidate.ModifiedAt.UTC(), candidate.ModifiedAt.UTC()
	}
	return makeSession(sessionInput{nativeID: candidate.Scope, state: progress,
		capture: progress.captureLevel(), partial: partial})
}
