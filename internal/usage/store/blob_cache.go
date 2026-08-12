package store

import (
	"container/list"
	"context"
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
	err        error
	transient  *transientBlobSnapshot
}

type blobSnapshotBuildRequest struct {
	ctx     context.Context
	key, id string
	source  *os.File
	before  os.FileInfo
	flight  *blobSnapshotFlight
}

type blobFlightWaitRequest struct {
	ctx    context.Context
	key    string
	source *os.File
	flight *blobSnapshotFlight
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
	if err := cache.prepareOpen(); err != nil {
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
			request := blobFlightWaitRequest{ctx: ctx, key: key, source: source, flight: flight}
			reader, retry, err := cache.waitForFlight(request)
			if retry {
				continue
			}
			return reader, err
		}
		flight := &blobSnapshotFlight{done: make(chan struct{}), generation: generation}
		cache.inFlight[key], cache.builds = flight, cache.builds+1
		cache.mu.Unlock()
		request := blobSnapshotBuildRequest{ctx: ctx, key: key, id: id, source: source,
			before: before, flight: flight}
		return cache.buildAndStore(request)
	}
}

func (cache *blobSnapshotCache) prepareOpen() error {
	if err := cache.ensureSession(); err != nil {
		return err
	}
	return cache.recoverSnapshots()
}

func (cache *blobSnapshotCache) waitForFlight(
	input blobFlightWaitRequest,
) (io.ReadCloser, bool, error) {
	waitErr := waitForBlobSnapshot(input.ctx, input.flight)
	if waitErr != nil {
		cache.releaseBlobSnapshotWaiter(input.key, input.flight)
		_ = input.source.Close()
		return nil, false, waitErr
	}
	reader, shared, err := cache.openCompletedFlight(input.ctx, input.flight)
	cache.releaseBlobSnapshotWaiter(input.key, input.flight)
	_ = input.source.Close()
	if shared || err != nil {
		return reader, false, err
	}
	return nil, true, nil
}

func (cache *blobSnapshotCache) snapshotGeneration() uint64 {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.generation
}

func (cache *blobSnapshotCache) releaseBlobSnapshotWaiter(key string, flight *blobSnapshotFlight) {
	cache.mu.Lock()
	flight.waiters--
	var release *transientBlobSnapshot
	if flight.complete && flight.waiters == 0 {
		// A newer flight may already own the key; the retained transient is still ours to drop.
		if cache.inFlight[key] == flight {
			delete(cache.inFlight, key)
		}
		release, flight.transient = flight.transient, nil
	}
	cache.mu.Unlock()
	if release != nil {
		_ = release.release()
	}
}

func (cache *blobSnapshotCache) openCompletedFlight(
	ctx context.Context, flight *blobSnapshotFlight,
) (io.ReadCloser, bool, error) {
	cache.mu.Lock()
	if flight.err != nil {
		err := flight.err
		cache.mu.Unlock()
		return nil, true, err
	}
	transient := flight.transient
	if transient == nil || !transient.retain() {
		cache.mu.Unlock()
		return nil, false, nil
	}
	cache.mu.Unlock()
	reader, err := openTransientBlobReader(ctx, transient)
	if err != nil {
		_ = transient.release()
	}
	return reader, true, err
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

func (cache *blobSnapshotCache) buildAndStore(
	input blobSnapshotBuildRequest,
) (reader io.ReadCloser, resultErr error) {
	built, err := cache.buildSnapshot(blobSnapshotBuild{ctx: input.ctx, source: input.source,
		before: input.before, expected: input.id, prefix: cache.session.prefix})
	cache.mu.Lock()
	defer func() {
		input.flight.err = resultErr
		input.flight.complete = true
		if input.flight.waiters == 0 {
			delete(cache.inFlight, input.key)
		}
		close(input.flight.done)
		cache.mu.Unlock()
	}()
	if err != nil {
		return nil, err
	}
	if input.flight.generation != cache.generation {
		return newCachedBlobReader(input.ctx, built.file, built.relative), nil
	}
	if !cache.cacheable(built.size) {
		refs := 1
		if input.flight.waiters > 0 {
			refs++
		}
		input.flight.transient = newTransientBlobSnapshot(built.relative, built.raw, refs)
		return newTransientBlobReader(input.ctx, built.file, input.flight.transient), nil
	}
	if err := cache.makeRoom(built.size); err != nil {
		_ = built.file.Close()
		_ = removeUsageFile(built.relative)
		return nil, err
	}
	entry := &blobSnapshotEntry{key: input.key, id: input.id, root: filepath.Clean(appdata.UsageDataRootPath()),
		relative: built.relative, size: built.size, source: built.source, raw: built.raw}
	entry.element = cache.recent.PushFront(entry)
	cache.entries[input.key], cache.totalBytes = entry, cache.totalBytes+built.size
	return newCachedBlobReader(input.ctx, built.file, ""), nil
}
