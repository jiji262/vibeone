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

type winnerReference struct {
	end  int64
	uuid string
}

type fileInspection struct {
	fingerprint usagecollector.FileFingerprint
	snapshotID  string
	fileID      string
	fileStamp   string
	partial     bool
	winners     map[string]usageWinner
	winnerRefs  []winnerReference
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
		fileID: identity, fileStamp: stamp, winners: map[string]usageWinner{},
	}
	if err := streamInspection(ctx, file, &inspection); err != nil {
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

func (collector *Collector) inspectCandidate(
	ctx context.Context, candidate usagecollector.Candidate, source sourceFile,
) (fileInspection, error) {
	file, err := openVerified(candidate.Path)
	if err != nil {
		return fileInspection{}, err
	}
	defer file.Close()
	if collector.observeInspection != nil {
		collector.observeInspection(candidate.Path, true)
	}
	inspection, err := inspectCandidatePrefix(ctx, candidateInspectionInput{
		file: file, candidate: candidate, source: source,
	})
	if err != nil {
		return fileInspection{}, err
	}
	expected := prefixExpectation{
		path: candidate.Path,
		opened: openedExpectation{
			identity: candidate.FileID, size: candidate.Size,
			modifiedAt: candidate.ModifiedAt, fileStamp: source.fileStamp,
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
		fileID: input.candidate.FileID, fileStamp: input.source.fileStamp, winners: map[string]usageWinner{},
	}
	if err := streamInspection(ctx, input.file, &inspection); err != nil {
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

func streamInspection(ctx context.Context, file *os.File, inspection *fileInspection) error {
	hash := sha256.New()
	section := io.NewSectionReader(file, 0, inspection.fingerprint.Size)
	reader := io.TeeReader(&contextReader{ctx: ctx, reader: section}, hash)
	buffered := bufio.NewReader(reader)
	var offset, lineNumber int64
	for {
		line, tooLong, consumed, err := readBoundedLine(buffered, maxClaudeLineBytes)
		offset += consumed
		if err == io.EOF {
			inspection.partial = tooLong || len(line) > 0
			break
		}
		if err != nil {
			return err
		}
		if tooLong || len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		lineNumber++
		indexInspectionLine(inspection, inspectionLine{content: line, end: offset, line: lineNumber})
	}
	inspection.snapshotID = fmt.Sprintf("sha256:%x", hash.Sum(nil))
	return nil
}

func indexInspectionLine(inspection *fileInspection, input inspectionLine) {
	line := bytes.TrimSpace(input.content)
	record, err := decodeRecord(line)
	if err != nil {
		return
	}
	if record.UUID != "" {
		inspection.winnerRefs = append(inspection.winnerRefs, winnerReference{end: input.end, uuid: record.UUID})
	}
	winnerInput := indexWinnerInput{path: inspection.fingerprint.Path, line: input.line, record: record}
	indexWinner(winnerInput, inspection.winners)
}
