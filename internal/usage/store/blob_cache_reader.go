package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"cursor/internal/appdata"
)

type cachedBlobReader struct {
	ctx      context.Context
	file     *os.File
	remove   string
	release  func() error
	once     sync.Once
	closeErr error
}

func newCachedBlobReader(ctx context.Context, file *os.File, remove string) *cachedBlobReader {
	return &cachedBlobReader{ctx: ctx, file: file, remove: remove}
}

func newTransientBlobReader(
	ctx context.Context, file *os.File, transient *transientBlobSnapshot,
) *cachedBlobReader {
	return &cachedBlobReader{ctx: ctx, file: file, release: transient.release}
}

func openTransientBlobReader(ctx context.Context, transient *transientBlobSnapshot) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := appdata.SecureOpenFile(transient.relative, os.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("open shared usage snapshot: %w", err)
	}
	info, statErr := file.Stat()
	if statErr != nil || !sameBlobFile(transient.raw, info) {
		_ = file.Close()
		return nil, errors.Join(statErr, fmt.Errorf("shared usage snapshot identity mismatch"))
	}
	return newTransientBlobReader(ctx, file, transient), nil
}

func (reader *cachedBlobReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.file.Read(buffer)
}

func (reader *cachedBlobReader) Seek(offset int64, whence int) (int64, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.file.Seek(offset, whence)
}

func (reader *cachedBlobReader) Close() error {
	reader.once.Do(func() {
		reader.closeErr = reader.file.Close()
		if reader.remove != "" {
			reader.closeErr = errors.Join(reader.closeErr, removeUsageFile(reader.remove))
		}
		if reader.release != nil {
			reader.closeErr = errors.Join(reader.closeErr, reader.release())
		}
	})
	return reader.closeErr
}

type transientBlobSnapshot struct {
	mu       sync.Mutex
	relative string
	raw      blobFileIdentity
	refs     int
}

func newTransientBlobSnapshot(relative string, raw blobFileIdentity, refs int) *transientBlobSnapshot {
	return &transientBlobSnapshot{relative: relative, raw: raw, refs: refs}
}

func (snapshot *transientBlobSnapshot) retain() bool {
	snapshot.mu.Lock()
	defer snapshot.mu.Unlock()
	if snapshot.refs == 0 {
		return false
	}
	snapshot.refs++
	return true
}

func (snapshot *transientBlobSnapshot) release() error {
	snapshot.mu.Lock()
	if snapshot.refs > 0 {
		snapshot.refs--
	}
	remove := snapshot.refs == 0
	snapshot.mu.Unlock()
	if remove {
		return removeUsageFile(snapshot.relative)
	}
	return nil
}
