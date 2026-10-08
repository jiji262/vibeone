package filelock

import (
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"
)

// tryAcquireHangGuard 只守「必须立即返回」方向:被守护的回归是在被占的锁上阻塞重试,
// 预算大小只决定失败要等多久,不决定能否检出。
const tryAcquireHangGuard = 10 * time.Second

// heldTryAttempts 是在被占的锁上反复尝试的次数,用来放大每次失败可能泄漏的 fd/句柄。
const heldTryAttempts = 12

// handleCountNoise 容忍计数本身带来的一个 fd/句柄抖动;漏关时会多出 heldTryAttempts 个。
const handleCountNoise = 1

func TestTryAcquireFileTakesFreeLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "free.lock")
	lock, err := tryAcquireGuarded(t, openTryLockFile(t, path))
	if err != nil || lock == nil {
		t.Fatalf("free lock = %#v, err %v", lock, err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestTryAcquireFileReportsLockHeldThroughSeparateOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.lock")
	held, err := TryAcquireFile(openTryLockFile(t, path))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	lock, err := tryAcquireGuarded(t, openTryLockFile(t, path))
	if lock != nil {
		_ = lock.Release()
		t.Fatal("try acquire crossed a held lock")
	}
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("held lock error = %v, want ErrLocked", err)
	}
}

func TestTryAcquireFileSucceedsAfterRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	file := openTryLockFile(t, path)
	if lock, err := tryAcquireGuarded(t, file); lock != nil || !errors.Is(err, ErrLocked) {
		t.Fatalf("held lock = %#v, err %v", lock, err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	lock, err := tryAcquireGuarded(t, file)
	if err != nil || lock == nil {
		t.Fatalf("retry after release = %#v, err %v", lock, err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestTryAcquireFileHeldAttemptsDoNotLeakResources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "leak.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	file := openTryLockFile(t, path)
	// 漏关的 *os.File 会被 GC finalizer 关掉;GC 开着就测不出漏关,这里先停掉 GC。
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	baselineHandles, countHandles := lockProcessResourceCount()
	if !countHandles {
		t.Skip("process handle count is unavailable on this platform")
	}
	for range heldTryAttempts {
		lock, err := TryAcquireFile(file)
		if lock != nil {
			_ = lock.Release()
			t.Fatal("try acquire crossed a permanently held lock")
		}
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("held lock error = %v, want ErrLocked", err)
		}
	}
	handles, _ := lockProcessResourceCount()
	if handles > baselineHandles+handleCountNoise {
		t.Fatalf("held attempts leaked handles: %d -> %d", baselineHandles, handles)
	}
}

func TestTryAcquireFileRejectsInvalidFileWithoutErrLocked(t *testing.T) {
	closed, err := os.OpenFile(filepath.Join(t.TempDir(), "closed.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]*os.File{"nil": nil, "closed": closed} {
		lock, err := TryAcquireFile(file)
		if lock != nil {
			_ = lock.Release()
			t.Fatalf("%s file produced a lock", name)
		}
		if err == nil || errors.Is(err, ErrLocked) {
			t.Fatalf("%s file error = %v, want a non-ErrLocked failure", name, err)
		}
	}
}

func openTryLockFile(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

// tryAcquireGuarded 在挂起守卫下调用 TryAcquireFile:它若在被占的锁上阻塞,测试变红而不是卡死。
func tryAcquireGuarded(t *testing.T, file *os.File) (*Lock, error) {
	t.Helper()
	result := make(chan fileLockTestResult, 1)
	go func() {
		lock, err := TryAcquireFile(file)
		result <- fileLockTestResult{lock: lock, err: err}
	}()
	select {
	case outcome := <-result:
		return outcome.lock, outcome.err
	case <-time.After(tryAcquireHangGuard):
		t.Fatalf("TryAcquireFile did not return within %s", tryAcquireHangGuard)
		return nil, nil
	}
}
