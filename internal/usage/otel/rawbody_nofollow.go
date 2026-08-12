package otel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const rawBodyReadChunkSize = 32 << 10

var (
	errRawBodyChanged    = errors.New("raw body file changed")
	errRawBodySymlink    = errors.New("raw body symbolic link rejected")
	errRawBodyNotRegular = errors.New("raw body entry is not regular")
	errRawBodyTooLarge   = errors.New("raw body file exceeds size limit")
)

func readBoundedRawBody(ctx context.Context, reader io.Reader, size, maxSize int64) ([]byte, []byte, error) {
	if size < 0 || maxSize <= 0 || maxSize > DefaultRawBodyMaxFileSize || size > maxSize {
		return nil, nil, errRawBodyTooLarge
	}
	payload, hasher := make([]byte, int(size)), sha256.New()
	offset := 0
	for offset < len(payload) {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		end := offset + rawBodyReadChunkSize
		if end > len(payload) {
			end = len(payload)
		}
		count, err := reader.Read(payload[offset:end])
		if count < 0 || count > end-offset {
			return nil, nil, io.ErrShortBuffer
		}
		if count > 0 {
			hasher.Write(payload[offset : offset+count])
			offset += count
		}
		if err != nil {
			if errors.Is(err, io.EOF) && offset < len(payload) {
				return nil, nil, errRawBodyChanged
			}
			if !errors.Is(err, io.EOF) {
				return nil, nil, err
			}
		}
		if count == 0 {
			return nil, nil, io.ErrNoProgress
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	var extra [1]byte
	count, err := reader.Read(extra[:])
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, ctxErr
	}
	if err := rawBodyEOFProbeError(count, err); err != nil {
		return nil, nil, err
	}
	return payload, hasher.Sum(nil), nil
}
func rawBodyEOFProbeError(count int, err error) error {
	if count != 0 {
		return errRawBodyChanged
	}
	if err == nil {
		return io.ErrNoProgress
	}
	return nil
}
func sameRawBodySnapshot(left, right rawBodySnapshot) bool {
	return left.identity == right.identity && left.size == right.size && left.modified.Equal(right.modified)
}
func sameRawBodyInfo(snapshot rawBodySnapshot, info os.FileInfo) bool {
	return info.Mode().IsRegular() && os.SameFile(snapshot.info, info) &&
		snapshot.size == info.Size() && snapshot.modified.Equal(info.ModTime().UTC())
}
func hashRawBodyIdentity(identity string) string {
	digest := sha256.Sum256([]byte(identity))
	return "sha256:" + hex.EncodeToString(digest[:])
}
func rawBodyOpenReason(err error) string {
	if errors.Is(err, errRawBodySymlink) {
		return "symlink"
	}
	if errors.Is(err, errRawBodyNotRegular) {
		return "not_regular"
	}
	return "file_unreadable"
}
func changedOrIO(err error) error {
	if errors.Is(err, errRawBodyChanged) || errors.Is(err, errRawBodySymlink) ||
		errors.Is(err, errRawBodyNotRegular) || errors.Is(err, os.ErrNotExist) {
		return errRawBodyChanged
	}
	return err
}
func safeGapPath(relative string) string {
	clean := filepath.ToSlash(filepath.Clean(relative))
	if clean == "." || (!filepath.IsAbs(relative) && clean != ".." && !strings.HasPrefix(clean, "../")) {
		return clean
	}
	digest := sha256.Sum256([]byte(relative))
	return "sha256:" + hex.EncodeToString(digest[:])
}
func safeGapError(reason string, err error) error {
	if err == nil {
		return errors.New(reason)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return rawBodyGapError{reason: reason, cause: err}
}

type rawBodyGapError struct {
	reason string
	cause  error
}

func (err rawBodyGapError) Error() string { return err.reason }
func (err rawBodyGapError) Unwrap() error { return err.cause }
