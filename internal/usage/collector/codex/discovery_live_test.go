package codex

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

const liveDiscoveryFixtureBytes = 34 << 20

func TestDiscoverKeepsFrozenActivePrefixWhileRolloutAppends(t *testing.T) {
	home, path := writeDenseDiscoveryRollout(t, "live-growing", liveDiscoveryFixtureBytes)
	t.Setenv("CODEX_HOME", home)
	stop := make(chan struct{})
	var started sync.WaitGroup
	started.Add(1)
	go appendDiscoveryLines(path, stop, &started)
	started.Wait()

	candidates, err := New().Discover(context.Background(), usage.DefaultSettings())
	close(stop)
	if err != nil {
		t.Fatalf("Discover() rejected active append: %v", err)
	}
	if len(candidates) != 1 || candidates[0].Path != path || candidates[0].Size < liveDiscoveryFixtureBytes {
		t.Fatalf("active candidates = %#v", candidates)
	}
}

func TestDiscoverSkipsBrokenFileWithoutDroppingOtherHistory(t *testing.T) {
	home, good := writeHomeSession(t, baseRollout("good-session"))
	broken := filepath.Join(home, "sessions", "broken.jsonl")
	if err := os.WriteFile(broken, []byte("not-json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)

	candidates, err := New().Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatalf("Discover() aborted for one broken file: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("metadata candidates = %#v, want good and deferred broken file", candidates)
	}
	foundGood := false
	for _, candidate := range candidates {
		foundGood = foundGood || candidate.Path == good
	}
	if !foundGood {
		t.Fatalf("Discover() dropped good history: %#v", candidates)
	}
}

func writeDenseDiscoveryRollout(t *testing.T, id string, minimum int64) (string, string) {
	t.Helper()
	home, path := writeHomeSession(t, baseMeta(id)+"\n")
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(minimum); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return home, path
}

func appendDiscoveryLines(path string, stop <-chan struct{}, started *sync.WaitGroup) {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	started.Done()
	if err != nil {
		return
	}
	defer file.Close()
	line := []byte(`{"timestamp":"2026-08-09T04:00:02Z","type":"response_item","payload":{}}` + "\n")
	for {
		select {
		case <-stop:
			return
		default:
			_, _ = file.Write(line)
			time.Sleep(time.Millisecond)
		}
	}
}
