package codex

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

const (
	maxCodexAppendHeapGrowth = 96 << 20
	codexAppendLineBytes     = 1 << 19
	codexAppendLineCount     = 256
)

func TestCodexPagedAppendStreams128MiB(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home, path := writeHomeSession(t, baseRollout("append-memory"))
	t.Setenv("CODEX_HOME", home)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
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
	instance := NewPersistent(repository, planner)
	cursor := scanCodexIntoStore(t, codexStoreScanInput{instance, database, base.Cursor{}})
	appendCodexLargeLines(t, path)
	baseline, peak, stop := startCodexHeapSampler()
	cursor = scanCodexIntoStore(t, codexStoreScanInput{instance, database, cursor})
	close(stop)
	if growth := peak.Load() - baseline; peak.Load() > baseline && growth > maxCodexAppendHeapGrowth {
		t.Fatalf("append peak heap growth = %d bytes, want <= %d", growth, maxCodexAppendHeapGrowth)
	}
	wantRoot, wantSize := codexFileDigestAndSize(t, path)
	if cursor.Offset != wantSize {
		t.Fatalf("append cursor offset = %d, want %d", cursor.Offset, wantSize)
	}
	assertCodexArtifactStream(t, codexArtifactStreamExpectation{database, wantRoot, wantSize})
}

type codexStoreScanInput struct {
	instance *Collector
	database *store.Store
	cursor   base.Cursor
}

func scanCodexIntoStore(t *testing.T, input codexStoreScanInput) base.Cursor {
	t.Helper()
	candidates, err := input.instance.Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(candidates) != 1 {
		t.Fatalf("Discover() = %#v, %v", candidates, err)
	}
	prepared, err := input.instance.PrepareScan(context.Background(), candidates[0])
	if err != nil {
		t.Fatal(err)
	}
	err = input.instance.ScanPages(context.Background(), base.ScanPageRequest{Candidate: prepared, Cursor: input.cursor},
		func(batch usage.IngestBatch, _ usage.CollectReport) error {
			if len(batch.Artifacts) > maxChunkPublishPage && len(batch.ArtifactManifests) == 0 {
				t.Fatalf("chunk publish page = %d, want <= %d", len(batch.Artifacts), maxChunkPublishPage)
			}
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

func appendCodexLargeLines(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefix := []byte(`{"timestamp":"2026-08-12T01:00:00Z","type":"response_item","payload":{"content":"`)
	suffix := []byte(`"}}` + "\n")
	padding := make([]byte, codexAppendLineBytes-len(prefix)-len(suffix))
	for index := range padding {
		padding[index] = 'x'
	}
	for index := 0; index < codexAppendLineCount; index++ {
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

func startCodexHeapSampler() (uint64, *atomic.Uint64, chan struct{}) {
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

func codexFileDigestAndSize(t *testing.T, path string) (string, int64) {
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

type codexArtifactStreamExpectation struct {
	database *store.Store
	rootID   string
	size     int64
}

func assertCodexArtifactStream(t *testing.T, expected codexArtifactStreamExpectation) {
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
