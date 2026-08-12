package collector

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	fingerprintWindowBytes = 64 * 1024
	maxCompleteLineBytes   = 64 * 1024 * 1024
)

// ErrLineTooLong marks a record that exceeds the bounded append reader.
var ErrLineTooLong = errors.New("collector line exceeds memory limit")

func isBackfillCandidate(source Collector, candidate Candidate, cutoff time.Time) bool {
	if provider, ok := source.(BackfillCandidateProvider); ok {
		return provider.IsBackfillCandidate(candidate)
	}
	return candidate.ModifiedAt.IsZero() || candidate.ModifiedAt.Before(cutoff)
}

// FileFingerprint identifies one parser view of a local source file.
type FileFingerprint struct {
	Path          string
	Size          int64
	ModifiedAt    time.Time
	HeadSHA256    string
	TailSHA256    string
	ParserVersion string
}

// Digest returns a deterministic SHA-256 digest of all fingerprint fields.
func (fingerprint FileFingerprint) Digest() string {
	values := []string{
		fingerprint.Path,
		strconv.FormatInt(fingerprint.Size, 10),
		strconv.FormatInt(fingerprint.ModifiedAt.UnixNano(), 10),
		fingerprint.HeadSHA256,
		fingerprint.TailSHA256,
		fingerprint.ParserVersion,
	}
	hash := sha256.New()
	for _, value := range values {
		_, _ = hash.Write([]byte(value))
		_, _ = hash.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil))
}

// FingerprintFile hashes bounded head and tail windows plus clean metadata.
func FingerprintFile(path, parserVersion string) (FileFingerprint, error) {
	cleanPath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return FileFingerprint{}, err
	}
	file, err := os.Open(cleanPath)
	if err != nil {
		return FileFingerprint{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return FileFingerprint{}, err
	}
	head, tail, err := headTailSHA256(file, info.Size())
	if err != nil {
		return FileFingerprint{}, err
	}
	return FileFingerprint{
		Path: cleanPath, Size: info.Size(), ModifiedAt: info.ModTime().UTC(),
		HeadSHA256: head, TailSHA256: tail, ParserVersion: parserVersion,
	}, nil
}

func headTailSHA256(file *os.File, size int64) (string, string, error) {
	window := int64(fingerprintWindowBytes)
	if size < window {
		window = size
	}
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

func readAtExact(file *os.File, buffer []byte, offset int64) error {
	read, err := file.ReadAt(buffer, offset)
	if err != nil && err != io.EOF {
		return err
	}
	if read != len(buffer) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// AppendResult describes the durable boundary reached while reading appended lines.
type AppendResult struct {
	NextOffset int64
	Lines      int
	Partial    bool
}

// ReadCompleteLines visits newline-terminated records within a discovery snapshot.
func ReadCompleteLines(path string, offset, endOffset int64, visit func([]byte) error) (AppendResult, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return AppendResult{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return AppendResult{}, err
	}
	if offset < 0 || endOffset < offset || endOffset > info.Size() {
		return AppendResult{}, fmt.Errorf("append range %d..%d outside file size %d", offset, endOffset, info.Size())
	}
	if offset > 0 {
		previous := []byte{0}
		if _, err := file.ReadAt(previous, offset-1); err != nil {
			return AppendResult{}, err
		}
		if previous[0] != '\n' {
			return AppendResult{}, fmt.Errorf("append offset %d is not a complete-line boundary", offset)
		}
	}
	section := io.NewSectionReader(file, offset, endOffset-offset)
	return walkCompleteLines(bufio.NewReader(section), offset, visit)
}

func walkCompleteLines(reader *bufio.Reader, offset int64, visit func([]byte) error) (AppendResult, error) {
	result := AppendResult{NextOffset: offset}
	for {
		line, err := readBoundedLine(reader, maxCompleteLineBytes)
		if err == io.EOF {
			result.Partial = len(line) > 0
			return result, nil
		}
		if err != nil {
			return result, err
		}
		if err := visit(line); err != nil {
			return result, err
		}
		result.NextOffset += int64(len(line))
		result.Lines++
	}
}

func readBoundedLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > limit {
			return nil, ErrLineTooLong
		}
		line = append(line, fragment...)
		if err == nil {
			return line, nil
		}
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}
