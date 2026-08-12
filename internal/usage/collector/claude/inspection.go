package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"

	usagecollector "cursor/internal/usage/collector"
)

type fileInspection struct {
	fingerprint usagecollector.FileFingerprint
	snapshotID  string
	fileID      string
	fileStamp   string
	partial     bool
}

type inspectionLine struct {
	content []byte
	end     int64
	line    int64
}

type candidateInspectionInput struct {
	file      *os.File
	candidate usagecollector.Candidate
	source    sourceFile
	records   *discoveryRecordWriter
}

type inspectCandidateInput struct {
	candidate usagecollector.Candidate
	source    sourceFile
	records   *discoveryRecordWriter
}

type streamInspectionInput struct {
	file       *os.File
	inspection *fileInspection
	records    *discoveryRecordWriter
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader *contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}

func inspectOpenedSnapshot(ctx context.Context, file *os.File) (fileInspection, error) {
	info, err := file.Stat()
	if err != nil {
		return fileInspection{}, err
	}
	identity, err := openedFileIdentity(file)
	if err != nil {
		return fileInspection{}, err
	}
	stamp := openedFileStamp(file)
	head, tail, err := headTailOpened(file, info.Size())
	if err != nil {
		return fileInspection{}, err
	}
	inspection := fileInspection{
		fingerprint: usagecollector.FileFingerprint{
			Path: filepath.Clean(file.Name()), Size: info.Size(), ModifiedAt: info.ModTime().UTC(),
			HeadSHA256: head, TailSHA256: tail, ParserVersion: parserVersion,
		},
		fileID: identity, fileStamp: stamp,
	}
	if err := streamInspection(ctx, streamInspectionInput{file: file, inspection: &inspection}); err != nil {
		return fileInspection{}, err
	}
	expected := prefixExpectation{
		path:   inspection.fingerprint.Path,
		opened: openedExpectation{identity: identity, size: info.Size(), modifiedAt: info.ModTime(), fileStamp: stamp},
		digest: inspection.snapshotID,
	}
	if err := verifyOpenedPrefix(ctx, file, expected); err != nil {
		return fileInspection{}, err
	}
	return inspection, nil
}

func (collector *Collector) inspectCandidate(ctx context.Context,
	input inspectCandidateInput,
) (fileInspection, error) {
	file, err := openVerified(input.candidate.Path)
	if err != nil {
		return fileInspection{}, err
	}
	defer file.Close()
	if collector.observeInspection != nil {
		collector.observeInspection(input.candidate.Path, true)
	}
	inspection, err := inspectCandidatePrefix(ctx, candidateInspectionInput{
		file: file, candidate: input.candidate, source: input.source, records: input.records,
	})
	if err != nil {
		return fileInspection{}, err
	}
	expected := prefixExpectation{
		path: input.candidate.Path,
		opened: openedExpectation{
			identity: input.candidate.FileID, size: input.candidate.Size,
			modifiedAt: input.candidate.ModifiedAt, fileStamp: input.source.fileStamp,
		},
		digest: inspection.snapshotID,
	}
	if err := verifyOpenedPrefix(ctx, file, expected); err != nil {
		return fileInspection{}, err
	}
	return inspection, nil
}

func inspectCandidatePrefix(ctx context.Context, input candidateInspectionInput) (fileInspection, error) {
	state, err := readPrefixState(input.file)
	if err != nil {
		return fileInspection{}, err
	}
	expected := openedExpectation{
		identity: input.candidate.FileID, size: input.candidate.Size,
		modifiedAt: input.candidate.ModifiedAt, fileStamp: input.source.fileStamp,
	}
	if err := validatePrefixState(state, expected); err != nil {
		return fileInspection{}, err
	}
	head, tail, err := headTailOpened(input.file, input.candidate.Size)
	if err != nil {
		return fileInspection{}, err
	}
	inspection := fileInspection{
		fingerprint: usagecollector.FileFingerprint{
			Path: input.candidate.Path, Size: input.candidate.Size, ModifiedAt: input.candidate.ModifiedAt,
			HeadSHA256: head, TailSHA256: tail, ParserVersion: parserVersion,
		},
		fileID: input.candidate.FileID, fileStamp: input.source.fileStamp,
	}
	if err := streamInspection(ctx, streamInspectionInput{
		file: input.file, inspection: &inspection, records: input.records,
	}); err != nil {
		return fileInspection{}, err
	}
	return inspection, nil
}

func headTailOpened(file *os.File, size int64) (string, string, error) {
	window := min(size, fingerprintTailBytes)
	head := make([]byte, window)
	if err := readAtExact(file, head, 0); err != nil {
		return "", "", err
	}
	tail := make([]byte, window)
	if err := readAtExact(file, tail, size-window); err != nil {
		return "", "", err
	}
	return sha256Hex(head), sha256Hex(tail), nil
}

func streamInspection(ctx context.Context, input streamInspectionInput) error {
	hash := sha256.New()
	section := io.NewSectionReader(input.file, 0, input.inspection.fingerprint.Size)
	reader := io.TeeReader(&contextReader{ctx: ctx, reader: section}, hash)
	buffered := bufio.NewReader(reader)
	var offset, lineNumber int64
	for {
		line, tooLong, consumed, err := readBoundedLine(buffered, maxClaudeLineBytes)
		offset += consumed
		if err == io.EOF {
			input.inspection.partial = tooLong || len(line) > 0
			break
		}
		if err != nil {
			return err
		}
		if tooLong || len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		lineNumber++
		if err := indexInspectionLine(input.records,
			inspectionLine{content: line, end: offset, line: lineNumber}); err != nil {
			return err
		}
	}
	input.inspection.snapshotID = fmt.Sprintf("sha256:%x", hash.Sum(nil))
	if input.records != nil {
		return input.records.Flush()
	}
	return nil
}

func indexInspectionLine(records *discoveryRecordWriter, input inspectionLine) error {
	if records == nil {
		return nil
	}
	line := bytes.TrimSpace(input.content)
	record, err := decodeRecord(line)
	if err != nil {
		return nil
	}
	return records.Add(input, record)
}
