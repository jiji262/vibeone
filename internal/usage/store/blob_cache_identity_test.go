package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
)

func TestBlobSnapshotCacheRejectsSameIdentitySourceRewrite(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(2, 1<<20)
	original := bytes.Repeat([]byte("a"), 64<<10)
	artifact, err := store.Put(context.Background(), bytes.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	_ = readBlobRange(t, store, artifact.ID, 0, 1)
	path, _ := appdata.UsageBlobPath(artifact.ID)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeCompressedFixture(t, path, bytes.Repeat([]byte("b"), len(original)))
	after, err := os.Stat(path)
	if err != nil || after.Size() != before.Size() {
		t.Fatalf("rewritten source size = %d, err=%v", after.Size(), err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	reader, err := store.Open(context.Background(), artifact.ID)
	if reader != nil {
		_ = reader.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("same-identity rewrite reader=%T err=%v", reader, err)
	}
}

func TestBlobSnapshotCacheRemovesMissingSnapshotBeforeRebuild(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(3, 1<<20)
	artifact, err := store.Put(context.Background(), strings.NewReader("cached snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	_ = readBlobRange(t, store, artifact.ID, 0, 1)
	key := filepath.Clean(appdata.UsageDataRootPath()) + "\x00" + artifact.ID
	store.cache.mu.Lock()
	old := store.cache.entries[key]
	store.cache.mu.Unlock()
	if old == nil {
		t.Fatal("missing initial snapshot entry")
	}
	if err := removeUsageFile(old.relative); err != nil {
		t.Fatal(err)
	}
	_ = readBlobRange(t, store, artifact.ID, 0, 1)
	store.cache.mu.Lock()
	current, entries, lru := store.cache.entries[key], len(store.cache.entries), store.cache.recent.Len()
	store.cache.mu.Unlock()
	if current == nil || current == old || entries != 1 || lru != 1 {
		t.Fatalf("entry=%p old=%p entries=%d lru=%d", current, old, entries, lru)
	}
}
