package codex

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func TestMostCompletePrefersCleanCopyOverLargerCorruptTail(t *testing.T) {
	modified := time.Date(2026, 8, 9, 1, 0, 0, 0, time.UTC)
	clean := physicalFile{
		candidate: base.Candidate{Path: "clean", Scope: "same", Size: 100, ModifiedAt: modified},
		index:     fileIndex{ParsedRecords: 3, CompleteBytes: 100},
	}
	corrupt := physicalFile{
		candidate: base.Candidate{Path: "corrupt", Scope: "same", Size: 110, ModifiedAt: modified.Add(time.Second)},
		index:     fileIndex{ParsedRecords: 3, CompleteBytes: 100, Partial: true, Corrupt: true},
	}
	selected := selectPhysicalFiles([]physicalFile{corrupt, clean})
	if len(selected) != 1 || selected[0].candidate.Path != "clean" {
		t.Fatalf("selected = %#v", selected)
	}
}

func TestDiscoverPrunesIndexesForRemovedFiles(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("pruned-session"))
	t.Setenv("CODEX_HOME", home)
	collector := New()
	if _, err := collector.Discover(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := collector.Discover(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(collector.indexes) != 0 {
		t.Fatalf("cached indexes = %d, want 0", len(collector.indexes))
	}
}

func TestDiscoverySkipsSymlinkJSONL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires Windows privileges")
	}
	home := t.TempDir()
	target := filepath.Join(t.TempDir(), "target.jsonl")
	if err := os.WriteFile(target, []byte(baseRollout("linked-session")), 0o600); err != nil {
		t.Fatal(err)
	}
	sessions := filepath.Join(home, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(sessions, "linked.jsonl")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	candidates, err := New().Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(candidates) != 0 {
		t.Fatalf("symlink discovery = %#v, %v", candidates, err)
	}
}
