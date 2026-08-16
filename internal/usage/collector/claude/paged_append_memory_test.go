package claude

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
	"cursor/internal/usage/store"

	"cursor/internal/usage/usagetest"
)

const maxClaudeAppendHeapGrowth = 96 << 20

func TestClaudeAppendStreams128MiBWithoutWholeDelta(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, "history")
	path := filepath.Join(root, "projects", "p", "append-memory.jsonl")
	writeClaudeFile(t, path, `{"type":"summary","content":"seed"}`+"\n")
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repository := store.NewDiscoveryIndexRepository(database)
	planner := RawAppendPlannerFunc(func(ctx context.Context,
		request usage.ArtifactAppendRequest,
	) (usage.ArtifactAppendSeed, error) {
		return database.PrepareLineArtifactAppend(ctx, request)
	})
	instance := newAppendMemoryCollector(t, appendMemoryCollectorInput{root, repository, planner})
	cursor := scanClaudeIntoStore(t, claudeStoreScanInput{instance, database, root, base.Cursor{}})
	appendClaudeMegabyteLines(t, path, 128)
	candidate := discoverPlanningCandidates(t, instance, root)[0]
	if err := instance.PrepareScanRun(context.Background(), []base.Candidate{candidate}); err != nil {
		t.Fatal(err)
	}
	baseline, peak, stop := startClaudeHeapSampler()
	cursor = scanClaudeIntoStore(t, claudeStoreScanInput{instance, database, root, cursor})
	close(stop)
	growth := peak.Load() - baseline
	if peak.Load() > baseline && growth > maxClaudeAppendHeapGrowth {
		t.Fatalf("append peak heap growth = %d bytes, want <= %d", growth, maxClaudeAppendHeapGrowth)
	}
	wantRoot, wantSize := fileDigestAndSize(t, path)
	if cursor.Offset != wantSize {
		t.Fatalf("append cursor offset = %d, want %d", cursor.Offset, wantSize)
	}
	assertClaudeArtifactStream(t, claudeArtifactStreamExpectation{database, wantRoot, wantSize})
}

func TestClaudeAppendSeedMismatchRebuildsFromZeroWithNewLineage(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home, root, path := claudeAppendTestPaths(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	writeClaudeFile(t, path, `{"type":"summary","content":"seed"}`+"\n")
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	mismatch := false
	planner := RawAppendPlannerFunc(func(ctx context.Context,
		request usage.ArtifactAppendRequest,
	) (usage.ArtifactAppendSeed, error) {
		seed, err := database.PrepareLineArtifactAppend(ctx, request)
		if mismatch {
			seed.PreviousBytes++
		}
		return seed, err
	})
	repository := store.NewDiscoveryIndexRepository(database)
	instance := newAppendMemoryCollector(t, appendMemoryCollectorInput{root, repository, planner})
	cursor := scanClaudeIntoStore(t, claudeStoreScanInput{instance, database, root, base.Cursor{}})
	before, ok := loadState(cursor.Cursor)
	if !ok {
		t.Fatal("initial Claude checkpoint state missing")
	}
	appendFile(t, path, `{"type":"summary","content":"next"}`+"\n")
	mismatch = true
	cursor = scanClaudeIntoStore(t, claudeStoreScanInput{instance, database, root, cursor})
	after, ok := loadState(cursor.Cursor)
	if !ok || after.RawGeneration != before.RawGeneration+1 || after.RawRootID == before.RawRootID {
		t.Fatalf("seed mismatch state = %#v, before %#v", after, before)
	}
}

func claudeAppendTestPaths(t *testing.T) (string, string, string) {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, "history")
	return home, root, filepath.Join(root, "projects", "p", "append-seed.jsonl")
}

type appendMemoryCollectorInput struct {
	root       string
	repository *store.DiscoveryIndexRepository
	planner    RawAppendPlannerFunc
}

func newAppendMemoryCollector(t *testing.T, input appendMemoryCollectorInput) *Collector {
	t.Helper()
	return New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{},
		DesktopDataDirs: []string{}, DiscoveryIndex: input.repository, DiscoveryRecords: input.repository,
		RawAppendPlanner: input.planner, Now: time.Now})
}

type claudeStoreScanInput struct {
	instance *Collector
	database *store.Store
	root     string
	cursor   base.Cursor
}

func scanClaudeIntoStore(t *testing.T, input claudeStoreScanInput) base.Cursor {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{input.root}
	candidates, err := input.instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("Discover() = %#v, %v", candidates, err)
	}
	if err := input.instance.PrepareScanRun(context.Background(), candidates); err != nil {
		t.Fatal(err)
	}
	request := base.ScanPageRequest{Candidate: candidates[0], Cursor: input.cursor}
	err = input.instance.ScanPages(context.Background(), request,
		func(batch usage.IngestBatch, _ usage.CollectReport) error {
			if batch.Checkpoint != nil {
				input.cursor = *batch.Checkpoint
			}
			return input.database.Ingest(context.Background(), batch)
		})
	if err != nil {
		t.Fatal(err)
	}
	return input.cursor
}

func appendClaudeMegabyteLines(t *testing.T, path string, count int) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefix, suffix := []byte(`{"type":"summary","content":"`), []byte(`"}`+"\n")
	padding := make([]byte, (1<<20)-len(prefix)-len(suffix))
	for index := range padding {
		padding[index] = 'x'
	}
	for index := 0; index < count; index++ {
		if _, err = file.Write(prefix); err == nil {
			_, err = file.Write(padding)
		}
		if err == nil {
			_, err = file.Write(suffix)
		}
		if err != nil {
			break
		}
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
}

func startClaudeHeapSampler() (uint64, *atomic.Uint64, chan struct{}) {
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	peak := &atomic.Uint64{}
	peak.Store(stats.HeapAlloc)
	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				runtime.ReadMemStats(&stats)
				for current := peak.Load(); stats.HeapAlloc > current && !peak.CompareAndSwap(current, stats.HeapAlloc); {
				}
			case <-stop:
				return
			}
		}
	}()
	return stats.HeapAlloc, peak, stop
}

func fileDigestAndSize(t *testing.T, path string) (string, int64) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	size, copyErr := io.Copy(hash, file)
	if err := errors.Join(copyErr, file.Close()); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("sha256:%x", hash.Sum(nil)), size
}

type claudeArtifactStreamExpectation struct {
	database *store.Store
	rootID   string
	size     int64
}

func assertClaudeArtifactStream(t *testing.T, expected claudeArtifactStreamExpectation) {
	t.Helper()
	reader, err := expected.database.OpenArtifact(context.Background(), expected.rootID)
	if err != nil {
		t.Fatal(err)
	}
	read, copyErr := io.Copy(io.Discard, reader)
	if err := errors.Join(copyErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	if read != expected.size {
		t.Fatalf("reconstructed artifact bytes = %d, want %d", read, expected.size)
	}
}
