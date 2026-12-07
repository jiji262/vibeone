package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

const maxChunkPublishPage = 16

type codexPageWriter struct {
	emit       base.ScanPageEmitter
	candidate  base.Candidate
	session    usage.Session
	seeded     bool
	requests   []usage.LogicalRequest
	chunks     []usage.Artifact
	duplicates int
	skipped    int
	warnings   []string
}

type codexPageScanInput struct {
	candidate base.Candidate
	cursor    base.Cursor
	lineage   base.Cursor
	snapshot  snapshot
	emit      base.ScanPageEmitter
}

func (collector *Collector) ScanPages(ctx context.Context, input base.ScanPageRequest, emit base.ScanPageEmitter) error {
	if emit == nil {
		return fmt.Errorf("Codex page emitter is required")
	}
	candidate, cursor := input.Candidate, input.Cursor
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
	pageInput := codexPageScanInput{
		candidate: prepared, cursor: cursor, lineage: cursor, snapshot: snapshot, emit: emit,
	}
	err = collector.scanPreparedPages(ctx, pageInput)
	if !errors.Is(err, ErrRawAppendRequiresRebuild) || cursor.Cursor == "" {
		return err
	}
	pageInput.cursor = base.Cursor{}
	return collector.scanPreparedPages(ctx, pageInput)
}

func (collector *Collector) scanPreparedPages(ctx context.Context, input codexPageScanInput) error {
	pageState, err := collector.prepareCodexPagedState(ctx, input)
	if err != nil {
		return err
	}
	if pageState.complete {
		batch := usage.IngestBatch{Status: usage.CollectStatusComplete}
		// 仅在文件发生迁移(如移入 archived_sessions)时回写新路径;路径与内容皆未变则零写事务跳过。
		if input.cursor.Path != input.candidate.Path {
			input.cursor.Path = input.candidate.Path
			batch.Checkpoint = &input.cursor
		}
		return input.emit(batch, usage.CollectReport{Status: usage.CollectStatusComplete, Deduplicated: 1})
	}
	writer := &codexPageWriter{emit: input.emit, candidate: input.candidate,
		session: sessionFact(input.snapshot.index.Header, pageState.state, input.candidate.Path)}
	parseInput := codexPagedParseInput{ctx: ctx, candidate: input.candidate, snapshot: input.snapshot,
		state: pageState.state, digest: pageState.digest, offset: pageState.offset,
		appendSeed: pageState.appendSeed, writer: writer}
	result, err := collector.parsePagedRange(parseInput)
	if err != nil {
		return err
	}
	if input.snapshot.index.Partial {
		return writer.emitPartial(sessionFact(input.snapshot.index.Header, result.state, input.candidate.Path))
	}
	return collector.emitPagedFinal(codexPagedFinalInput{candidate: input.candidate,
		snapshot: input.snapshot, previousRoot: pageState.previousRoot, result: result, writer: writer})
}

type codexPagedState struct {
	state        scanState
	digest       hash.Hash
	previousRoot string
	offset       int64
	appendSeed   usage.ArtifactAppendSeed
	complete     bool
}

func (collector *Collector) prepareCodexPagedState(
	ctx context.Context, input codexPageScanInput,
) (codexPagedState, error) {
	state, digest, restored := restorePagedCursor(input.candidate, input.cursor, input.snapshot.index)
	if restored && input.cursor.Offset == input.snapshot.index.CompleteBytes && !input.snapshot.index.Partial {
		return codexPagedState{state: state, digest: digest, complete: true}, nil
	}
	if !restored || collector.appendPlanner == nil {
		state = initialState(input.snapshot.index)
		generation, previousRoot := rawLineage(input.lineage)
		state.RawGeneration = generation
		return codexPagedState{state: state, digest: sha256.New(), previousRoot: previousRoot}, nil
	}
	seed, err := collector.prepareCodexAppendSeed(ctx, input.candidate, state)
	if err != nil {
		return codexPagedState{}, err
	}
	if seed.PreviousBytes != input.cursor.Offset {
		return codexPagedState{}, ErrRawAppendRequiresRebuild
	}
	return codexPagedState{state: state, digest: digest, previousRoot: state.RawRootID,
		offset: input.cursor.Offset, appendSeed: seed}, nil
}

type pagedParseResult struct {
	state       scanState
	hash        hash.Hash
	segments    []usage.ArtifactSegment
	reusePrefix int
}

type codexPagedParseInput struct {
	ctx        context.Context
	candidate  base.Candidate
	snapshot   snapshot
	state      scanState
	digest     hash.Hash
	offset     int64
	appendSeed usage.ArtifactAppendSeed
	writer     *codexPageWriter
}

type artifactByteRange struct{ offset, length int64 }

type codexPagedLineConsumer struct {
	input     codexPagedParseInput
	result    *pagedParseResult
	segments  *codexAppendSegments
	retainRaw bool
}

func (collector *Collector) parsePagedRange(input codexPagedParseInput) (pagedParseResult, error) {
	result := pagedParseResult{state: input.state, hash: input.digest}
	builder := newRawSegmentBuilder(input.writer.publishSegment)
	segments := newCodexAppendSegments(builder, input.appendSeed)
	retainRaw := usage.RetainRawEvidence && !input.snapshot.index.Partial
	startDuplicates, startSkipped := input.state.DuplicateCount, input.state.SkippedTokenCount
	consumer := codexPagedLineConsumer{input: input, result: &result,
		segments: segments, retainRaw: retainRaw}
	complete, partial, err := walkSnapshot(input.candidate.Path, input.offset,
		input.snapshot.index.CompleteBytes, consumer.consume)
	if err != nil {
		return result, err
	}
	if partial || complete != input.snapshot.index.CompleteBytes {
		return result, retryGap(fmt.Errorf("Codex complete-line boundary changed during scan"))
	}
	if retainRaw {
		result.segments, result.reusePrefix, err = segments.Finish()
		if err != nil {
			return result, err
		}
	}
	input.writer.duplicates = result.state.DuplicateCount - startDuplicates
	input.writer.skipped = result.state.SkippedTokenCount - startSkipped
	if input.writer.skipped > 0 {
		input.writer.warnings = append(input.writer.warnings, "Codex token totals overflowed and were skipped")
	}
	return result, input.writer.flushIntermediate()
}

func (consumer *codexPagedLineConsumer) consume(line []byte, lineOffset int64) error {
	if err := consumer.input.ctx.Err(); err != nil {
		return err
	}
	var record rolloutRecord
	if json.Unmarshal(bytes.TrimSpace(line), &record) != nil {
		return fmt.Errorf("parse Codex record at %d", lineOffset)
	}
	span := artifactByteRange{offset: lineOffset, length: int64(len(line))}
	owner := rawLineOwner(&consumer.result.state, record, span)
	_, _ = consumer.result.hash.Write(line)
	if consumer.retainRaw {
		if err := consumer.segments.Add(line, owner); err != nil {
			return err
		}
	}
	request := applyRecord(&consumer.result.state, consumer.input.snapshot, record)
	consumer.result.state.RawLineCount++
	if request != nil {
		return consumer.input.writer.addRequest(*request)
	}
	return nil
}

func rawLineOwner(state *scanState, record rolloutRecord, span artifactByteRange) usage.ArtifactLineOwnership {
	sessionID := usage.CanonicalSessionID(usage.SourceCodex, state.NativeID)
	ownerType, ownerID := usage.LineSubjectSession, sessionID
	if record.Type == "turn_context" {
		_, state.RawOwnerID = requestIdentity(state.NativeID, state.RawTokenSeen+1)
	}
	if record.Type != "session_meta" && state.RawOwnerID != "" {
		ownerType, ownerID = usage.LineSubjectRequest, state.RawOwnerID
	}
	return usage.ArtifactLineOwnership{ByteStart: span.offset, ByteLength: span.length,
		LineIndex: state.RawLineCount, SubjectType: ownerType, SubjectID: ownerID,
		Confidence: usage.OwnershipExact}
}

func rootID(digest hash.Hash) string { return "sha256:" + hex.EncodeToString(digest.Sum(nil)) }

var _ base.PagedScanner = (*Collector)(nil)
