package store

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cursor/internal/appdata"
)

const (
	defaultBlobCacheEntries = 8
	// Keep verified raw snapshots reusable for paged reads of large artifacts,
	// while capping their aggregate on-disk footprint.
	defaultBlobCacheBytes = int64(256 << 20)
	maxBlobRangeOffset    = int64(64 << 20)
	maxBlobRangeBytes     = int64(4 << 20)
	staleBlobTempAge      = 24 * time.Hour
)

var sharedBlobSnapshots = newBlobSnapshotCache(defaultBlobCacheEntries, defaultBlobCacheBytes)

type blobSnapshotEntry struct {
	key, id, root, relative string
	size                    int64
	source, raw             blobFileIdentity
	element                 *list.Element
}

type blobSnapshotFlight struct {
	done       chan struct{}
	complete   bool
	waiters    uint64
	generation uint64
}

type blobSnapshotCache struct {
	mu                   sync.Mutex
	entries              map[string]*blobSnapshotEntry
	inFlight             map[string]*blobSnapshotFlight
	recent               *list.List
	maxEntries           int
	maxBytes, totalBytes int64
	builds               uint64
	generation           uint64
	buildSnapshot        func(blobSnapshotBuild) (builtBlobSnapshot, error)
	recovery             sync.Once
	session              *blobCacheSession
}

func newBlobSnapshotCache(maxEntries int, maxBytes int64) *blobSnapshotCache {
	return &blobSnapshotCache{
		entries: make(map[string]*blobSnapshotEntry), inFlight: make(map[string]*blobSnapshotFlight),
		recent: list.New(), maxEntries: maxEntries, maxBytes: maxBytes, buildSnapshot: buildVerifiedRawSnapshot,
	}
}

func isBlobTempName(name string) bool {
	return strings.HasPrefix(name, "blob-") || strings.HasPrefix(name, "open-") ||
		strings.HasPrefix(name, "cache-") || strings.HasPrefix(name, "gc-")
}

func isSessionManagedBlobCache(name string) bool {
	return name == filepath.Base(blobCacheRecoveryLock) || strings.HasPrefix(name, blobCacheSessionPrefix) ||
		strings.HasPrefix(name, "cache-"+blobCacheSessionPrefix)
}

func (cache *blobSnapshotCache) open(ctx context.Context, id string, opener func() (*os.File, error)) (io.ReadCloser, error) {
	if err := cache.ensureSession(); err != nil {
		return nil, err
	}
	if err := cache.recoverSnapshots(); err != nil {
		return nil, err
	}
	key := filepath.Clean(appdata.UsageDataRootPath()) + "\x00" + id
	for {
		generation := cache.snapshotGeneration()
		source, before, err := openBlobSnapshotSource(opener)
		if err != nil {
			return nil, err
		}
		reader, hit, err := cache.openCachedEntry(ctx, key, before, source, generation)
		if err != nil || hit {
			return closeSourceForCacheResult(source, reader, err)
		}
		cache.mu.Lock()
		if generation != cache.generation {
			cache.mu.Unlock()
			_ = source.Close()
			continue
		}
		if flight := cache.inFlight[key]; flight != nil && !flight.complete {
			flight.waiters++
			cache.mu.Unlock()
			waitErr := waitForBlobSnapshot(ctx, flight)
			cache.releaseBlobSnapshotWaiter(key, flight)
			_ = source.Close()
			if waitErr != nil {
				return nil, waitErr
			}
			continue
		}
		flight := &blobSnapshotFlight{done: make(chan struct{}), generation: generation}
		cache.inFlight[key], cache.builds = flight, cache.builds+1
		cache.mu.Unlock()
		return cache.buildAndStore(key, id, source, before, flight, ctx)
	}
}

func (cache *blobSnapshotCache) snapshotGeneration() uint64 {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.generation
}

func (cache *blobSnapshotCache) releaseBlobSnapshotWaiter(key string, flight *blobSnapshotFlight) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	flight.waiters--
	if flight.complete && flight.waiters == 0 && cache.inFlight[key] == flight {
		delete(cache.inFlight, key)
	}
}

func openBlobSnapshotSource(opener func() (*os.File, error)) (*os.File, os.FileInfo, error) {
	source, err := opener()
	if err != nil {
		return nil, nil, err
	}
	before, err := source.Stat()
	if err != nil {
		_ = source.Close()
		return nil, nil, fmt.Errorf("stat compressed usage blob: %w", err)
	}
	return source, before, nil
}

func closeSourceForCacheResult(source *os.File, reader io.ReadCloser, openErr error) (io.ReadCloser, error) {
	if openErr != nil {
		_ = source.Close()
		return nil, openErr
	}
	if err := source.Close(); err != nil {
		_ = reader.Close()
		return nil, err
	}
	return reader, nil
}

func waitForBlobSnapshot(ctx context.Context, flight *blobSnapshotFlight) error {
	select {
	case <-flight.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (cache *blobSnapshotCache) buildAndStore(key, id string, source *os.File, before os.FileInfo, flight *blobSnapshotFlight, ctx context.Context) (io.ReadCloser, error) {
	built, err := cache.buildSnapshot(blobSnapshotBuild{ctx: ctx, source: source, before: before, expected: id, prefix: cache.session.prefix})
	cache.mu.Lock()
	defer func() {
		flight.complete = true
		if flight.waiters == 0 {
			delete(cache.inFlight, key)
		}
		close(flight.done)
		cache.mu.Unlock()
	}()
	if err != nil {
		return nil, err
	}
	if flight.generation != cache.generation || !cache.cacheable(built.size) {
		return newCachedBlobReader(ctx, built.file, built.relative), nil
	}
	if err := cache.makeRoom(built.size); err != nil {
		_ = built.file.Close()
		_ = removeUsageFile(built.relative)
		return nil, err
	}
	entry := &blobSnapshotEntry{key: key, id: id, root: filepath.Clean(appdata.UsageDataRootPath()),
		relative: built.relative, size: built.size, source: built.source, raw: built.raw}
	entry.element = cache.recent.PushFront(entry)
	cache.entries[key], cache.totalBytes = entry, cache.totalBytes+built.size
	return newCachedBlobReader(ctx, built.file, ""), nil
}

func (cache *blobSnapshotCache) openEntry(ctx context.Context, entry *blobSnapshotEntry, source os.FileInfo) (io.ReadCloser, bool, error) {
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

type cachedBlobReader struct {
	ctx      context.Context
	file     *os.File
	remove   string
	once     sync.Once
	closeErr error
}

func newCachedBlobReader(ctx context.Context, file *os.File, remove string) *cachedBlobReader {
	return &cachedBlobReader{ctx: ctx, file: file, remove: remove}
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
	})
	return reader.closeErr
}
