package claude

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"

	usagecollector "cursor/internal/usage/collector"
)

type streamCursorInput struct {
	candidate usagecollector.Candidate
	cursor    usagecollector.Cursor
	meta      fileMeta
}

type streamWalkInput struct {
	file   *os.File
	size   int64
	start  int64
	digest hash.Hash
}

func (collector *Collector) walkStreamingCandidate(ctx context.Context, input changedScanInput) (snapshot, scanResult, error) {
	file, identity, err := openStreamingCandidate(input.candidate, input.setup.meta)
	if err != nil {
		return snapshot{}, scanResult{}, err
	}
	defer file.Close()
	cursorInput := streamCursorInput{
		candidate: input.candidate, cursor: input.cursor,
		meta: input.setup.meta,
	}
	state, start, digest, err := collector.streamingStateForCursor(ctx, file, cursorInput)
	if err != nil {
		return snapshot{}, scanResult{}, err
	}
	result := scanResult{state: state}
	result.addWarning("raw JSONL evidence omitted for snapshots above %d bytes", maxClaudeRawArtifactBytes)
	winners := collector.newWinnerCursor(ctx, winnerCursorInput{path: input.candidate.Path,
		afterLine: state.Session.LineCount, endOffset: input.candidate.Size})
	consume := consumeContext{candidate: input.candidate, meta: input.setup.meta, winners: winners}
	walkInput := streamWalkInput{file: file, size: input.candidate.Size, start: start, digest: digest}
	source, err := walkSnapshotStream(ctx, walkInput, collector.lineVisitor(ctx, consume, &result))
	if err != nil {
		return snapshot{}, scanResult{}, err
	}
	if err := verifyOpenedMinimum(file, identity, input.candidate.Size); err != nil {
		return snapshot{}, scanResult{}, err
	}
	if source.artifactID != input.setup.meta.snapshotID {
		return snapshot{}, scanResult{}, fmt.Errorf("Claude candidate content changed after discovery")
	}
	return source, result, nil
}

func openStreamingCandidate(candidate usagecollector.Candidate, meta fileMeta) (*os.File, string, error) {
	file, err := openVerified(candidate.Path)
	if err != nil {
		return nil, "", err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, "", err
	}
	identity, err := openedFileIdentity(file)
	if err != nil || identity != meta.fileID || info.Size() < candidate.Size {
		file.Close()
		return nil, "", fmt.Errorf("Claude candidate changed after discovery")
	}
	return file, identity, nil
}

func (collector *Collector) streamingStateForCursor(ctx context.Context, file *os.File,
	input streamCursorInput,
) (checkpointState, int64, hash.Hash, error) {
	fresh := sha256.New()
	state, valid := loadState(input.cursor.Cursor)
	if !valid || filepath.Clean(input.cursor.Path) != filepath.Clean(input.candidate.Path) {
		return newCheckpointState(), 0, fresh, nil
	}
	if input.cursor.Offset < 0 || input.cursor.Offset > input.candidate.Size {
		return newCheckpointState(), 0, fresh, nil
	}
	winner, err := collector.winnerDigest(ctx, input.candidate.Path, input.cursor.Offset)
	if err != nil {
		return checkpointState{}, 0, nil, err
	}
	if winner != state.WinnerDigest {
		return newCheckpointState(), 0, fresh, nil
	}
	if err := verifyStreamBoundary(file, input.cursor.Offset); err != nil {
		return checkpointState{}, 0, nil, err
	}
	digest, err := hashFilePrefix(ctx, file, input.cursor.Offset)
	if err != nil {
		return checkpointState{}, 0, nil, err
	}
	if digestID(digest) != state.SnapshotDigest {
		return newCheckpointState(), 0, fresh, nil
	}
	return state, input.cursor.Offset, digest, nil
}

func verifyStreamBoundary(file *os.File, offset int64) error {
	if offset == 0 {
		return nil
	}
	last := []byte{0}
	if err := readAtExact(file, last, offset-1); err != nil {
		return err
	}
	if last[0] != '\n' {
		return fmt.Errorf("Claude offset %d is not a complete-line boundary", offset)
	}
	return nil
}

func hashFilePrefix(ctx context.Context, file *os.File, size int64) (hash.Hash, error) {
	digest := sha256.New()
	section := io.NewSectionReader(file, 0, size)
	reader := &contextReader{ctx: ctx, reader: section}
	read, err := io.CopyBuffer(digest, reader, make([]byte, 32*1024))
	if err != nil {
		return nil, err
	}
	if read != size {
		return nil, io.ErrUnexpectedEOF
	}
	return digest, nil
}

func walkSnapshotStream(ctx context.Context, input streamWalkInput, visit func([]byte) error) (snapshot, error) {
	if input.start < 0 || input.start > input.size {
		return snapshot{}, fmt.Errorf("Claude offset %d outside snapshot size %d", input.start, input.size)
	}
	remaining := input.size - input.start
	section := io.NewSectionReader(input.file, input.start, remaining)
	reader := io.TeeReader(&contextReader{ctx: ctx, reader: section}, input.digest)
	partial, oversized, err := walkLines(reader, maxClaudeLineBytes, visit)
	if err != nil {
		return snapshot{}, err
	}
	position, err := section.Seek(0, io.SeekCurrent)
	if err != nil || position != remaining {
		return snapshot{}, io.ErrUnexpectedEOF
	}
	return snapshot{
		artifactID: digestID(input.digest), rawRetained: false,
		partial: partial, oversized: oversized,
	}, nil
}

func digestID(digest hash.Hash) string {
	return fmt.Sprintf("sha256:%x", digest.Sum(nil))
}
