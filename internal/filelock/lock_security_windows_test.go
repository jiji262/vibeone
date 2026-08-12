//go:build windows

package filelock

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAcquireUsesSameLockForCaseAlias(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Alias.Lock")
	assertWindowsAliasBlocks(t, path, strings.ToUpper(path))
}

func TestAcquireUsesSameLockForLongPathAlias(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.lock")
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	assertWindowsAliasBlocks(t, path, extendedWindowsPath(absolute))
}

func TestAcquireRejectsDirectoryReparsePoint(t *testing.T) {
	realDir := filepath.Join(t.TempDir(), "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(realDir), "junction")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	if lock, err := Acquire(filepath.Join(link, "lock")); err == nil {
		lock.Release()
		t.Fatal("directory reparse point accepted")
	}
}

func TestAcquireCreatesMissingParentDirectories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "nested", "lock")
	lock, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatal("missing lock parent was not created as a directory")
	}
}

func assertWindowsAliasBlocks(t *testing.T, path, alias string) {
	t.Helper()
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan *Lock, 1)
	failure := make(chan error, 1)
	go func() {
		lock, acquireErr := Acquire(alias)
		if acquireErr != nil {
			failure <- acquireErr
			return
		}
		result <- lock
	}()
	select {
	case lock := <-result:
		lock.Release()
		t.Fatal("alias crossed held lock")
	case err := <-failure:
		t.Fatalf("alias acquire failed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case lock := <-result:
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	case err := <-failure:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("alias remained blocked after release")
	}
}
