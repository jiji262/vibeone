//go:build !windows

package filelock

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestAcquireRejectsSymlinkLockFile(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.lock")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked.lock")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if lock, err := Acquire(link); err == nil {
		lock.Release()
		t.Fatal("symlink lock file accepted")
	}
}

func TestAcquireRejectsFIFOWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe.lock")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		lock, err := Acquire(path)
		if lock != nil {
			_ = lock.Release()
		}
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("FIFO lock file accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("FIFO lock file blocked open")
	}
}

func TestAcquireRestrictsLockFileToOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.lock")
	if err := os.WriteFile(path, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	lock, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("lock mode = %o", got)
	}
}

func TestAcquireRejectsSymlinkLockParent(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(realDir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	linkedDir := filepath.Join(root, "linked")
	if err := os.Symlink(realDir, linkedDir); err != nil {
		t.Fatal(err)
	}
	if lock, err := Acquire(filepath.Join(linkedDir, "state", "lock")); err == nil {
		lock.Release()
		t.Fatal("symlink lock parent accepted")
	}
}

func TestAcquirePreservesExistingParentMode(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "shared")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := Acquire(filepath.Join(parent, "state", "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	info, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("existing parent mode changed to %o", got)
	}
}

func TestAcquirePreservesTempRootMode(t *testing.T) {
	rootInfo, err := os.Stat("/tmp")
	if err != nil {
		t.Skipf("inspect /tmp: %v", err)
	}
	dir, err := os.MkdirTemp("/tmp", "cursorhub-filelock-")
	if err != nil {
		t.Skipf("create /tmp fixture: %v", err)
	}
	defer os.RemoveAll(dir)
	lock, err := Acquire(filepath.Join(dir, "state", "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	after, err := os.Stat("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode().Perm() != rootInfo.Mode().Perm() {
		t.Fatalf("/tmp mode changed from %o to %o", rootInfo.Mode().Perm(), after.Mode().Perm())
	}
}
