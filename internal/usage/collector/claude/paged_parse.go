package claude

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"hash"
	"io"
	"os"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type claudePagedParse struct {
	digest      hash.Hash
	segments    []usage.ArtifactSegment
	reusePrefix int
	partial     bool
}

type claudePagedLine struct {
	raw    []byte
	offset int64
}

type claudePagedParseInput struct {
	ctx        context.Context
	file       *os.File
	candidate  base.Candidate
	setup      scanSetup
	offset     int64
	appendSeed usage.ArtifactAppendSeed
	digest     hash.Hash
	result     *scanResult
	writer     *claudePageWriter
	winners    *winnerCursor
}

type claudePagedReaderInput struct {
	claudePagedParseInput
	reader    *bufio.Reader
	segments  *claudeAppendSegments
	parsed    *claudePagedParse
	retainRaw bool
}

func (collector *Collector) parseClaudePagedRange(input claudePagedParseInput) (claudePagedParse, error) {
	parsed := claudePagedParse{digest: input.digest}
	retainRaw := usage.RetainRawEvidence && !input.setup.meta.partial
	builder := newClaudeSegmentBuilder(input.writer.publishSegment)
	segments := newClaudeAppendSegments(builder, input.appendSeed)
	section := io.NewSectionReader(input.file, input.offset, input.candidate.Size-input.offset)
	reader := bufio.NewReader(io.TeeReader(&contextReader{ctx: input.ctx, reader: section}, input.digest))
	position, err := collector.readClaudePagedLines(claudePagedReaderInput{
		claudePagedParseInput: input, reader: reader, segments: segments,
		parsed: &parsed, retainRaw: retainRaw,
	})
	if err != nil {
		return parsed, err
	}
	if position != input.candidate.Size && !parsed.partial {
		return parsed, io.ErrUnexpectedEOF
	}
	if retainRaw {
		var finishErr error
		parsed.segments, parsed.reusePrefix, finishErr = segments.Finish()
		if finishErr != nil {
			return parsed, finishErr
		}
	}
	return parsed, input.writer.flushIntermediate()
}

func (collector *Collector) readClaudePagedLines(input claudePagedReaderInput) (int64, error) {
	position := input.offset
	for {
		line, tooLong, consumed, err := readBoundedLine(input.reader, maxClaudeLineBytes)
		if err == io.EOF {
			input.parsed.partial = tooLong || len(line) > 0
			break
		}
		if err != nil {
			return position, err
		}
		if tooLong {
			// 保留 raw 时跳行会在 manifest 上留下无法覆盖的字节洞,只能硬失败;
			// facts-only 与非分页路径(walkLines)同构:跳过超长行继续消化,
			// 一个巨型工具结果不该废掉整个文件的摄入。
			if input.retainRaw {
				return position, fmt.Errorf("Claude JSONL line exceeds %d bytes", maxClaudeLineBytes)
			}
			// 与 walkLines 一致:超长行不计入 LineCount,状态在两条解析路径间保持同构。
			input.result.addWarning("skipped oversized JSONL line at byte %d (exceeds %d bytes)",
				position, maxClaudeLineBytes)
			position += consumed
			continue
		}
		consume := claudePagedConsumeInput{line: claudePagedLine{raw: line, offset: position},
			setup: input.setup, result: input.result, writer: input.writer, segments: input.segments,
			parsed: input.parsed, winners: input.winners,
			retainRaw: input.retainRaw}
		if err := collector.consumeClaudePagedLine(consume); err != nil {
			return position, err
		}
		position += consumed
	}
	return position, nil
}

type claudePagedConsumeInput struct {
	line      claudePagedLine
	setup     scanSetup
	result    *scanResult
	writer    *claudePageWriter
	segments  *claudeAppendSegments
	parsed    *claudePagedParse
	winners   *winnerCursor
	retainRaw bool
}

func (collector *Collector) consumeClaudePagedLine(input claudePagedConsumeInput) error {
	ownerType := usage.LineSubjectSession
	ownerID := usage.CanonicalSessionID(usage.SourceClaude, input.writer.candidate.Scope)
	trimmed := bytes.TrimSpace(input.line.raw)
	if len(trimmed) != 0 {
		input.result.state.Session.LineCount++
		record, err := decodeRecord(trimmed)
		if err != nil {
			input.result.addWarning("malformed JSONL line %d", input.result.state.Session.LineCount)
			input.result.skipped++
		} else {
			if err := collector.consumeRecord(record, consumeContext{candidate: input.writer.candidate,
				meta: input.setup.meta, winners: input.winners}, input.result); err != nil {
				return err
			}
		}
		requestOwner, err := input.writer.takeFacts(input.result)
		if err != nil {
			return err
		}
		if requestOwner != "" {
			ownerType, ownerID = usage.LineSubjectRequest, requestOwner
		}
	}
	owner := usage.ArtifactLineOwnership{ByteStart: input.line.offset, ByteLength: int64(len(input.line.raw)),
		LineIndex: input.result.state.RawLineCount, SubjectType: ownerType, SubjectID: ownerID,
		Confidence: usage.OwnershipExact}
	input.result.state.RawLineCount++
	if !input.retainRaw {
		return nil
	}
	return input.segments.Add(input.line.raw, owner)
}
