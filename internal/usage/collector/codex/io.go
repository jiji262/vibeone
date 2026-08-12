package codex

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"

	base "cursor/internal/usage/collector"
)

const tailGuardBytes int64 = 4096
const headGuardBytes int64 = 64 * 1024
const snapshotLineLimit = 64 * 1024 * 1024
const snapshotMemoryLimit int64 = 512 * 1024 * 1024

func walkSnapshot(path string, start, size int64, visit func([]byte, int64) error) (int64, bool, error) {
	file, err := openRegularSnapshot(path)
	if err != nil {
		return start, false, err
	}
	defer file.Close()
	if start < 0 || start > size {
		return start, false, fmt.Errorf("snapshot offset %d outside size %d", start, size)
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return start, false, err
	}
	reader := bufio.NewReader(io.LimitReader(file, size-start))
	offset := start
	for {
		line, readErr := readSnapshotLine(reader, snapshotLineLimit)
		if readErr == io.EOF {
			return offset, len(line) > 0, nil
		}
		if readErr != nil {
			return offset, false, readErr
		}
		if err := visit(line, offset); err != nil {
			return offset, false, err
		}
		offset += int64(len(line))
	}
}

func walkSnapshotContent(content []byte, start, size int64, visit func([]byte, int64) error) (int64, bool, error) {
	if start < 0 || size < start || size > int64(len(content)) {
		return start, false, fmt.Errorf("snapshot range %d..%d outside %d bytes", start, size, len(content))
	}
	reader := bufio.NewReader(bytes.NewReader(content[start:size]))
	offset := start
	for {
		line, readErr := readSnapshotLine(reader, snapshotLineLimit)
		if readErr == io.EOF {
			return offset, len(line) > 0, nil
		}
		if readErr != nil {
			return offset, false, readErr
		}
		if err := visit(line, offset); err != nil {
			return offset, false, err
		}
		offset += int64(len(line))
	}
}

func readSnapshot(path string, size int64) ([]byte, error) {
	length, err := checkedSnapshotLength(size)
	if err != nil {
		return nil, err
	}
	file, err := openRegularSnapshot(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content := make([]byte, length)
	if _, err := io.ReadFull(file, content); err != nil {
		return nil, err
	}
	return content, nil
}

func checkedSnapshotLength(size int64) (int, error) {
	if size < 0 || size > snapshotMemoryLimit || uint64(size) > uint64(^uint(0)>>1) {
		return 0, fmt.Errorf("snapshot size %d does not fit memory", size)
	}
	return int(size), nil
}

func openRegularSnapshot(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("snapshot is not a regular file: %s", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		_ = file.Close()
		return nil, fmt.Errorf("snapshot changed while opening: %s", path)
	}
	return file, nil
}

func currentFileStamp(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("snapshot is not a regular file: %s", path)
	}
	fileID, changeToken := platformFileMetadata(path, info)
	if fileID == "" || changeToken == "" {
		return "", nil
	}
	return fileID + "\x00" + changeToken, nil
}

func readSnapshotLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > limit {
			return nil, base.ErrLineTooLong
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

func hashSnapshot(path string, size int64) (string, error) {
	file, err := openRegularSnapshot(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(file, size))
	if err != nil {
		return "", err
	}
	if written != size {
		return "", io.ErrUnexpectedEOF
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func tailHash(path string, offset int64) (string, error) {
	if offset <= 0 {
		return "", nil
	}
	file, err := openRegularSnapshot(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	length := tailGuardBytes
	if offset < length {
		length = offset
	}
	content := make([]byte, length)
	read, err := file.ReadAt(content, offset-length)
	if err != nil && err != io.EOF {
		return "", err
	}
	if int64(read) != length {
		return "", io.ErrUnexpectedEOF
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), nil
}

func headHash(path string, offset int64) (string, error) {
	file, err := openRegularSnapshot(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	length := headGuardBytes
	if offset < length {
		length = offset
	}
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(file, length))
	if err != nil {
		return "", err
	}
	if written != length {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func fingerprintTailHash(path string, size int64) (string, error) {
	file, err := openRegularSnapshot(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	length := headGuardBytes
	if size < length {
		length = size
	}
	content := make([]byte, length)
	read, err := file.ReadAt(content, size-length)
	if err != nil && err != io.EOF {
		return "", err
	}
	if int64(read) != length {
		return "", io.ErrUnexpectedEOF
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), nil
}

func hashSnapshotContent(content []byte, size int64) (string, error) {
	length, err := contentLength(content, size)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(content[:length])
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func tailHashContent(content []byte, offset int64) (string, error) {
	length, err := contentLength(content, offset)
	if err != nil || length == 0 {
		return "", err
	}
	start := length - minInt(length, int(tailGuardBytes))
	sum := sha256.Sum256(content[start:length])
	return hex.EncodeToString(sum[:]), nil
}

func contentLength(content []byte, size int64) (int, error) {
	length, err := checkedSnapshotLength(size)
	if err != nil || length > len(content) {
		return 0, fmt.Errorf("snapshot prefix %d outside %d bytes", size, len(content))
	}
	return length, nil
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func stableID(kind string, values ...string) string {
	hash := sha256.New()
	_, _ = hash.Write([]byte(kind))
	for _, value := range values {
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write([]byte(value))
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil))
}

func stringInt(value int64) string { return fmt.Sprintf("%d", value) }
