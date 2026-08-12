package store

import (
	"context"
	"io"
	"os"
)

func (cache *blobSnapshotCache) openCachedEntry(ctx context.Context, key string, before os.FileInfo, source *os.File, generation uint64) (io.ReadCloser, bool, error) {
	cache.mu.Lock()
	entry := cache.entries[key]
	unchanged := generation == cache.generation
	cache.mu.Unlock()
	if entry == nil || !unchanged {
		return nil, false, nil
	}
	identity, err := hashCompressedSource(ctx, source, before)
	if err != nil {
		return nil, false, err
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if generation != cache.generation || cache.entries[key] != entry {
		return nil, false, nil
	}
	if identity.compressedHash != entry.source.compressedHash {
		return nil, false, cache.drop(entry)
	}
	reader, valid, err := cache.openEntry(ctx, entry, before)
	if valid {
		cache.recent.MoveToFront(entry.element)
	} else if err == nil {
		err = cache.drop(entry)
	}
	return reader, valid, err
}
