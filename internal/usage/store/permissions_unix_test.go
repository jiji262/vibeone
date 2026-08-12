//go:build !windows

package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenAppliesOwnerOnlyPermissions(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "usage-private")
	path := filepath.Join(directory, "usage.db")
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	assertMode(t, directory, 0o700)
	assertMode(t, path, 0o600)
	for _, sidecar := range []string{path + "-wal", path + "-shm"} {
		assertMode(t, sidecar, 0o600)
	}
}

func TestOpenRejectsIntermediateDirectorySymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(root, "linked")
	if err := os.Symlink(target, linked); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(linked, "nested", "usage.db")
	if store, err := Open(context.Background(), path); err == nil {
		_ = store.Close()
		t.Fatal("database under symlinked directory was accepted")
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %o, want %o", path, got, want)
	}
}
