package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

const (
	fingerprintTailBytes      int64 = 64 * 1024
	maxClaudeLineBytes              = 8 * 1024 * 1024
	maxClaudeRawArtifactBytes       = 64 * 1024 * 1024
)

var errUnsafeFile = errors.New("Claude JSONL symlink, reparse point, or non-regular file rejected")

type snapshot struct {
	artifactID  string
	content     []byte
	rawRetained bool
	partial     bool
	oversized   int
}

type openedExpectation struct {
	identity   string
	size       int64
	modifiedAt time.Time
	fileStamp  string
}

func readVerifiedSnapshot(ctx context.Context, candidate usagecollector.Candidate, meta fileMeta) (snapshot, error) {
	if candidate.Size > maxClaudeRawArtifactBytes {
		return snapshot{}, fmt.Errorf("Claude raw artifact size %d is unsupported", candidate.Size)
	}
	file, err := openVerified(candidate.Path)
	if err != nil {
		return snapshot{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return snapshot{}, err
	}
	identity, err := openedFileIdentity(file)
	if err != nil || identity != meta.fileID || info.Size() < candidate.Size {
		return snapshot{}, fmt.Errorf("Claude candidate changed after discovery")
	}
	content, err := readSnapshotContent(ctx, file, candidate.Size)
	if err != nil {
		return snapshot{}, err
	}
	if err := verifyOpenedMinimum(file, identity, candidate.Size); err != nil {
		return snapshot{}, err
	}
	artifactID := usage.ComputeArtifactID(content)
	if artifactID != meta.snapshotID {
		return snapshot{}, fmt.Errorf("Claude candidate content changed after discovery")
	}
	partial := len(content) > 0 && content[len(content)-1] != '\n'
	return snapshot{artifactID: artifactID, content: content, rawRetained: usage.RetainRawEvidence, partial: partial}, nil
}

func verifyCandidateStamp(ctx context.Context, candidate usagecollector.Candidate, meta fileMeta) error {
	file, err := openVerified(candidate.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	expected := prefixExpectation{
		path: candidate.Path,
		opened: openedExpectation{
			identity: meta.fileID, size: candidate.Size,
			modifiedAt: candidate.ModifiedAt, fileStamp: meta.fileStamp,
		},
		digest: meta.snapshotID,
	}
	return verifyOpenedPrefix(ctx, file, expected)
}

func readSnapshotContent(ctx context.Context, file *os.File, size int64) ([]byte, error) {
	if size < 0 || size > maxClaudeRawArtifactBytes {
		return nil, fmt.Errorf("Claude snapshot size %d is unsupported", size)
	}
	reader := io.NewSectionReader(file, 0, size)
	var content bytes.Buffer
	buffer := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count, err := reader.Read(buffer)
		_, _ = content.Write(buffer[:count])
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if int64(content.Len()) != size {
		return nil, io.ErrUnexpectedEOF
	}
	return content.Bytes(), nil
}

func verifyOpenedFile(file *os.File, expected openedExpectation) error {
	currentID, err := openedFileIdentity(file)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil || currentID != expected.identity || info.Size() != expected.size || !info.ModTime().Equal(expected.modifiedAt) {
		return fmt.Errorf("Claude candidate changed while discovering")
	}
	if expected.fileStamp != "" && openedFileStamp(file) != expected.fileStamp {
		return fmt.Errorf("Claude candidate changed while discovering")
	}
	return nil
}

func verifyOpenedMinimum(file *os.File, identity string, minimumSize int64) error {
	currentID, err := openedFileIdentity(file)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil || currentID != identity || info.Size() < minimumSize {
		return fmt.Errorf("Claude candidate changed while reading")
	}
	return nil
}

func readAtExact(file *os.File, content []byte, offset int64) error {
	read, err := file.ReadAt(content, offset)
	if err != nil && err != io.EOF {
		return err
	}
	if read != len(content) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return fmt.Sprintf("%x", sum[:])
}

func walkSnapshotContent(source snapshot, offset int64, visit func([]byte) error) (snapshot, error) {
	if offset < 0 || offset > int64(len(source.content)) {
		return snapshot{}, fmt.Errorf("Claude offset %d outside snapshot size %d", offset, len(source.content))
	}
	if offset > 0 && source.content[offset-1] != '\n' {
		return snapshot{}, fmt.Errorf("Claude offset %d is not a complete-line boundary", offset)
	}
	partial, oversized, err := walkLines(bytes.NewReader(source.content[offset:]), int(maxClaudeLineBytes), visit)
	source.partial, source.oversized = partial, oversized
	return source, err
}

func walkLines(reader io.Reader, limit int, visit func([]byte) error) (bool, int, error) {
	buffered := bufio.NewReader(reader)
	oversized := 0
	for {
		line, tooLong, _, err := readBoundedLine(buffered, limit)
		if err == io.EOF {
			return tooLong || len(line) > 0, oversized, nil
		}
		if err != nil {
			return false, oversized, err
		}
		if tooLong {
			oversized++
			continue
		}
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			if err := visit(line); err != nil {
				return false, oversized, err
			}
		}
	}
}

func readBoundedLine(reader *bufio.Reader, limit int) ([]byte, bool, int64, error) {
	var line []byte
	tooLong := false
	var consumed int64
	for {
		fragment, err := reader.ReadSlice('\n')
		consumed += int64(len(fragment))
		if !tooLong && len(line)+len(fragment) > limit {
			line, tooLong = nil, true
		} else if !tooLong {
			line = append(line, fragment...)
		}
		if err == nil {
			return line, tooLong, consumed, nil
		}
		if err != bufio.ErrBufferFull {
			return line, tooLong, consumed, err
		}
	}
}
