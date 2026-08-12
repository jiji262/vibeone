package store

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
)

func (cache *blobSnapshotCache) openEntry(
	ctx context.Context, entry *blobSnapshotEntry, source os.FileInfo,
) (io.ReadCloser, bool, error) {
	if !sameBlobFile(entry.source, source) {
		return nil, false, nil
	}
	file, err := appdata.SecureOpenFile(entry.relative, os.O_RDONLY, 0)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("open verified usage snapshot: %w", err)
	}
	info, err := file.Stat()
	if err != nil || !sameBlobFile(entry.raw, info) {
		_ = file.Close()
		return nil, false, err
	}
	return newCachedBlobReader(ctx, file, ""), true, nil
}

func (cache *blobSnapshotCache) cacheable(size int64) bool {
	return cache.maxEntries > 0 && size >= 0 && size <= cache.maxBytes
}

func (cache *blobSnapshotCache) makeRoom(size int64) error {
	for cache.recent.Len() >= cache.maxEntries || cache.totalBytes+size > cache.maxBytes {
		entry, _ := cache.recent.Back().Value.(*blobSnapshotEntry)
		if err := cache.drop(entry); err != nil {
			return fmt.Errorf("evict verified usage snapshot: %w", err)
		}
	}
	return nil
}

func (cache *blobSnapshotCache) drop(entry *blobSnapshotEntry) error {
	if entry.root == filepath.Clean(appdata.UsageDataRootPath()) {
		if err := removeUsageFile(entry.relative); err != nil {
			return err
		}
	}
	if cache.entries[entry.key] == entry {
		delete(cache.entries, entry.key)
	}
	cache.recent.Remove(entry.element)
	cache.totalBytes -= entry.size
	return nil
}

func (cache *blobSnapshotCache) invalidate(id string) error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	key := filepath.Clean(appdata.UsageDataRootPath()) + "\x00" + id
	cache.generation++
	if entry := cache.entries[key]; entry != nil {
		return cache.drop(entry)
	}
	return nil
}
