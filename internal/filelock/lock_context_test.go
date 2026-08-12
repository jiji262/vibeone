package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const contextCancellationAttempts = 12

func TestAcquireContextPreCanceledHasNoFilesystemSideEffect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "nested", "lock")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lock, err := AcquireContext(ctx, path)
	if lock != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled acquire = lock %#v, err %v", lock, err)
	}
	if _, statErr := os.Stat(filepath.Dir(path)); !os.IsNotExist(statErr) {
		t.Fatalf("pre-canceled acquire touched filesystem: %v", statErr)
	}
}

func TestAcquireContextCancelsBlockedPathLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "path-context.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	lock, err := AcquireContext(ctx, path)
	if lock != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked context acquire = lock %#v, err %v", lock, err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	reacquired, err := AcquireContext(context.Background(), path)
	if err != nil {
		t.Fatalf("reacquire after cancellation: %v", err)
	}
	if err := reacquired.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireContextCancellationDoesNotLeakResources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "path-resource.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	baselineGoroutines := runtime.NumGoroutine()
	baselineHandles, countHandles := lockProcessResourceCount()
	for range contextCancellationAttempts {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		lock, acquireErr := AcquireContext(ctx, path)
		cancel()
		if lock != nil {
			lock.Release()
			t.Fatal("context path lock crossed a permanently held lock")
		}
		if !errors.Is(acquireErr, context.DeadlineExceeded) {
			t.Fatalf("context path acquire = %v", acquireErr)
		}
	}
	assertLockResourcesStable(t, baselineGoroutines, baselineHandles, countHandles)
}

func TestAcquireFileContextCancelsWithoutLeakingWaiters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	baselineGoroutines := runtime.NumGoroutine()
	baselineHandles, countHandles := lockProcessResourceCount()
	for range contextCancellationAttempts {
		file, err := os.OpenFile(path, os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		lock, acquireErr := AcquireFileContext(ctx, file)
		cancel()
		closeErr := file.Close()
		if lock != nil {
			lock.Release()
			t.Fatal("context lock crossed a permanently held lock")
		}
		if !errors.Is(acquireErr, context.DeadlineExceeded) || closeErr != nil {
			t.Fatalf("context acquire = %v, close = %v", acquireErr, closeErr)
		}
	}
	assertLockResourcesStable(t, baselineGoroutines, baselineHandles, countHandles)
}

func TestAcquireFileContextAcquiresAfterRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context-release.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := make(chan fileLockTestResult, 1)
	go func() {
		lock, err := AcquireFileContext(ctx, file)
		result <- fileLockTestResult{lock: lock, err: errors.Join(err, file.Close())}
	}()
	select {
	case outcome := <-result:
		outcome.lock.Release()
		t.Fatalf("context acquire crossed held lock: %v", outcome.err)
	case <-time.After(30 * time.Millisecond):
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case outcome := <-result:
		if outcome.err != nil || outcome.lock == nil {
			t.Fatalf("context acquire after release = %#v", outcome)
		}
		if err := outcome.lock.Release(); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("context acquire remained blocked after release")
	}
}

type fileLockTestResult struct {
	lock *Lock
	err  error
}

func assertLockResourcesStable(t *testing.T, goroutines, handles int, countHandles bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		currentHandles, _ := lockProcessResourceCount()
		goroutinesStable := runtime.NumGoroutine() <= goroutines+2
		handlesStable := !countHandles || currentHandles <= handles+1
		if goroutinesStable && handlesStable {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	currentHandles, _ := lockProcessResourceCount()
	t.Fatalf("lock resources grew: goroutines %d -> %d, handles %d -> %d",
		goroutines, runtime.NumGoroutine(), handles, currentHandles)
}
