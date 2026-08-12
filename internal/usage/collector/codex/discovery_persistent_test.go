package codex

import (
	"context"
	"os"
	"runtime"
	"sync"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type memoryDiscoveryIndex struct {
	mu      sync.Mutex
	entries map[string]base.DiscoveryIndexEntry
	loads   int
	upserts int
}

func newMemoryDiscoveryIndex() *memoryDiscoveryIndex {
	return &memoryDiscoveryIndex{entries: make(map[string]base.DiscoveryIndexEntry)}
}

func (index *memoryDiscoveryIndex) Load(_ context.Context, metadata base.DiscoveryIndexMetadata) (base.DiscoveryIndexEntry, bool, error) {
	index.mu.Lock()
	defer index.mu.Unlock()
	index.loads++
	entry, found := index.entries[metadata.Path]
	if !found || entry.Metadata != metadata || base.ValidateDiscoveryIndexEntry(entry) != nil {
		return base.DiscoveryIndexEntry{}, false, nil
	}
	entry.Payload = append([]byte(nil), entry.Payload...)
	return entry, true, nil
}

func (index *memoryDiscoveryIndex) Upsert(_ context.Context, entries []base.DiscoveryIndexEntry) error {
	index.mu.Lock()
	defer index.mu.Unlock()
	for _, entry := range entries {
		entry.PayloadChecksum = base.DiscoveryPayloadChecksum(entry.Payload)
		entry.Payload = append([]byte(nil), entry.Payload...)
		index.entries[entry.Metadata.Path] = entry
		index.upserts++
	}
	return nil
}

func (index *memoryDiscoveryIndex) Prune(_ context.Context, _ base.DiscoveryIndexScope, paths []string) error {
	index.mu.Lock()
	defer index.mu.Unlock()
	keep := make(map[string]bool, len(paths))
	for _, path := range paths {
		keep[path] = true
	}
	for path := range index.entries {
		if !keep[path] {
			delete(index.entries, path)
		}
	}
	return nil
}

func (index *memoryDiscoveryIndex) Invalidate(_ context.Context, keys []base.DiscoveryIndexKey) error {
	index.mu.Lock()
	defer index.mu.Unlock()
	for _, key := range keys {
		delete(index.entries, key.Path)
	}
	return nil
}

func TestFreshCollectorPlansFromPersistentIndexWithoutOpeningContent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows chmod does not deny file content reads")
	}
	home, path := writeHomeSession(t, baseRollout("persistent-session"))
	t.Setenv("CODEX_HOME", home)
	repository := newMemoryDiscoveryIndex()
	first := NewWithDiscoveryIndex(repository)
	candidates, err := first.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.PrepareScan(context.Background(), candidates[0]); err != nil {
		t.Fatal(err)
	}
	if repository.upserts != 1 {
		t.Fatalf("initial discovery upserts = %d", repository.upserts)
	}

	restarted := NewWithDiscoveryIndex(repository)
	candidates, err = restarted.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	prepared, err := restarted.PrepareScan(context.Background(), candidates[0])
	if err != nil {
		t.Fatalf("persistent PrepareScan opened rollout content: %v", err)
	}
	if prepared.Identity == "" || repository.loads < 2 || repository.upserts != 1 {
		t.Fatalf("persistent plan identity/loads/upserts = %q/%d/%d", prepared.Identity,
			repository.loads, repository.upserts)
	}
}

func TestSameSizeRewriteWithRestoredMtimeMissesPersistentIndex(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("rewrite-session"))
	t.Setenv("CODEX_HOME", home)
	repository := newMemoryDiscoveryIndex()
	first := NewWithDiscoveryIndex(repository)
	initial, err := first.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.PrepareScan(context.Background(), initial[0]); err != nil {
		t.Fatal(err)
	}
	originalInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := []byte(string(content[:]))
	for index := range rewritten {
		if rewritten[index] == '1' && index+1 < len(rewritten) && rewritten[index+1] == '0' {
			rewritten[index], rewritten[index+1] = '2', '0'
			break
		}
	}
	if err := os.WriteFile(path, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, originalInfo.ModTime(), originalInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	restarted := NewWithDiscoveryIndex(repository)
	changed, err := restarted.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.PrepareScan(context.Background(), changed[0]); err != nil {
		t.Fatal(err)
	}
	if repository.upserts != 2 {
		t.Fatalf("same-size rewrite reused persistent index; upserts = %d", repository.upserts)
	}
}

var _ base.DiscoveryIndexRepository = (*memoryDiscoveryIndex)(nil)
