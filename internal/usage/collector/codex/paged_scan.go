package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

const maxChunkPublishPage = 64

type codexPageWriter struct {
	emit       base.ScanPageEmitter
	candidate  base.Candidate
	session    usage.Session
	seeded     bool
	requests   []usage.LogicalRequest
	chunks     []usage.Artifact
	segments   []usage.ArtifactSegment
	duplicates int
	skipped    int
	warnings   []string
}

func (collector *Collector) ScanPages(ctx context.Context, candidate base.Candidate, cursor base.Cursor, emit base.ScanPageEmitter) error {
	if emit == nil {
		return fmt.Errorf("Codex page emitter is required")
	}
	prepared, err := collector.ensurePrepared(ctx, candidate)
	if err != nil {
		return err
	}
	if err := validateCandidateSnapshot(prepared); err != nil {
		return retryGap(err)
	}
	snapshot, err := collector.loadSnapshot(prepared)
	if err != nil {
		return err
	}
	if !snapshot.selected {
		return emit(usage.IngestBatch{Status: usage.CollectStatusSkipped},
			usage.CollectReport{Status: usage.CollectStatusSkipped, Deduplicated: 1})
	}
	return collector.scanPreparedPages(ctx, prepared, cursor, snapshot, emit)
}

func (collector *Collector) scanPreparedPages(ctx context.Context, candidate base.Candidate, cursor base.Cursor, snapshot snapshot, emit base.ScanPageEmitter) error {
	state, digest, restored := restorePagedCursor(candidate, cursor, snapshot.index)
	if restored && cursor.Offset == snapshot.index.CompleteBytes && !snapshot.index.Partial {
		cursor.Path = candidate.Path
		return emit(usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &cursor},
			usage.CollectReport{Status: usage.CollectStatusComplete, Deduplicated: 1})
	}
	if restored && collector.appendPlanner == nil {
		restored = false
	}
	previousRoot, offset := "", int64(0)
	if restored {
		previousRoot, offset = state.RawRootID, cursor.Offset
	} else {
		state = initialState(snapshot.index)
		state.RawGeneration, previousRoot = rawLineage(cursor)
		digest = sha256.New()
	}
	writer := &codexPageWriter{emit: emit, candidate: candidate,
		session: sessionFact(snapshot.index.Header, state, candidate.Path)}
	result, err := collector.parsePagedRange(ctx, candidate, snapshot, state, digest, offset, restored, writer)
	if err != nil {
		return err
	}
	if snapshot.index.Partial {
		return writer.emitPartial(sessionFact(snapshot.index.Header, result.state, candidate.Path))
	}
	return collector.emitPagedFinal(ctx, candidate, snapshot, previousRoot, result, writer)
}

type pagedParseResult struct {
	state scanState
	hash  hash.Hash
	delta []byte
	lines []usage.ArtifactLineOwnership
}

func (collector *Collector) parsePagedRange(ctx context.Context, candidate base.Candidate, snapshot snapshot,
	state scanState, digest hash.Hash, offset int64, appendMode bool, writer *codexPageWriter,
) (pagedParseResult, error) {
	result := pagedParseResult{state: state, hash: digest}
	builder := newRawSegmentBuilder(writer.publishSegment)
	startDuplicates, startSkipped := state.DuplicateCount, state.SkippedTokenCount
	complete, partial, err := walkSnapshot(candidate.Path, offset, snapshot.index.CompleteBytes, func(line []byte, lineOffset int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var record rolloutRecord
		if json.Unmarshal(bytes.TrimSpace(line), &record) != nil {
			return fmt.Errorf("parse Codex record at %d", lineOffset)
		}
		owner := rawLineOwner(&result.state, record, lineOffset, int64(len(line)))
		_, _ = result.hash.Write(line)
		if appendMode {
			result.delta = append(result.delta, line...)
			result.lines = append(result.lines, owner)
		} else if err := builder.Add(line, owner); err != nil {
			return err
		}
		request := applyRecord(&result.state, snapshot, record)
		result.state.RawLineCount++
		if request != nil {
			return writer.addRequest(*request)
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	if partial || complete != snapshot.index.CompleteBytes {
		return result, retryGap(fmt.Errorf("Codex complete-line boundary changed during scan"))
	}
	if !appendMode {
		if err := builder.Flush(); err != nil {
			return result, err
		}
	}
	writer.segments = append(writer.segments, builder.segments...)
	writer.duplicates = result.state.DuplicateCount - startDuplicates
	writer.skipped = result.state.SkippedTokenCount - startSkipped
	if writer.skipped > 0 {
		writer.warnings = append(writer.warnings, "Codex token totals overflowed and were skipped")
	}
	return result, writer.flushIntermediate()
}

func rawLineOwner(state *scanState, record rolloutRecord, offset, length int64) usage.ArtifactLineOwnership {
	sessionID := usage.CanonicalSessionID(usage.SourceCodex, state.NativeID)
	ownerType, ownerID := usage.LineSubjectSession, sessionID
	if record.Type == "turn_context" {
		_, state.RawOwnerID = requestIdentity(state.NativeID, state.RawTokenSeen+1)
	}
	if record.Type != "session_meta" && state.RawOwnerID != "" {
		ownerType, ownerID = usage.LineSubjectRequest, state.RawOwnerID
	}
	return usage.ArtifactLineOwnership{ByteStart: offset, ByteLength: length,
		LineIndex: state.RawLineCount, SubjectType: ownerType, SubjectID: ownerID,
		Confidence: usage.OwnershipExact}
}

func rootID(digest hash.Hash) string { return "sha256:" + hex.EncodeToString(digest.Sum(nil)) }

var _ base.PagedScanner = (*Collector)(nil)
