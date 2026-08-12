package codex

import (
	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func (writer *codexPageWriter) addRequest(request usage.LogicalRequest) error {
	writer.requests = append(writer.requests, request)
	if len(writer.requests) < base.MaxScanPageFacts {
		return nil
	}
	return writer.flushRequests()
}

func (writer *codexPageWriter) flushRequests() error {
	if len(writer.requests) == 0 {
		return nil
	}
	if err := writer.emitSessionSeed(); err != nil {
		return err
	}
	requests := append([]usage.LogicalRequest(nil), writer.requests...)
	writer.requests = writer.requests[:0]
	return writer.emit(usage.IngestBatch{Status: usage.CollectStatusComplete, Requests: requests},
		usage.CollectReport{Status: usage.CollectStatusComplete, Imported: len(requests)})
}

func (writer *codexPageWriter) emitSessionSeed() error {
	if writer.seeded {
		return nil
	}
	writer.seeded = true
	return writer.emit(usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{writer.session}}, usage.CollectReport{Status: usage.CollectStatusComplete})
}

func (writer *codexPageWriter) publishSegment(segment usage.ArtifactSegment) error {
	writer.chunks = append(writer.chunks, usage.Artifact{ID: segment.ID, SourceID: usage.SourceCodex,
		MediaType: "application/x-ndjson", SizeBytes: segment.ByteLength,
		CapturedAt: writer.candidate.ModifiedAt, CaptureLevel: usage.CaptureLevelSessionOnly,
		Content: append([]byte(nil), segment.Content...)})
	if len(writer.chunks) < maxChunkPublishPage {
		return nil
	}
	return writer.flushChunks()
}

func (writer *codexPageWriter) flushChunks() error {
	if len(writer.chunks) == 0 {
		return nil
	}
	chunks := append([]usage.Artifact(nil), writer.chunks...)
	writer.chunks = writer.chunks[:0]
	return writer.emit(usage.IngestBatch{Status: usage.CollectStatusComplete, Artifacts: chunks},
		usage.CollectReport{Status: usage.CollectStatusComplete})
}

func (writer *codexPageWriter) flushIntermediate() error {
	if err := writer.flushRequests(); err != nil {
		return err
	}
	return writer.flushChunks()
}

func (writer *codexPageWriter) emitPartial(session usage.Session) error {
	batch := usage.IngestBatch{Status: usage.CollectStatusPartial, Sessions: []usage.Session{session}}
	report := usage.CollectReport{Status: usage.CollectStatusPartial, Imported: 1,
		Deduplicated: writer.duplicates, Skipped: writer.skipped,
		Warnings: append(append([]string(nil), writer.warnings...), "rollout has an incomplete or corrupt tail")}
	return writer.emit(batch, report)
}

func (writer *codexPageWriter) prepublishManifestSegments(manifest *usage.ArtifactManifest) error {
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
