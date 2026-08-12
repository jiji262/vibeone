package filelock

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestAcquireSerializesAnotherProcess(t *testing.T) {
	if os.Getenv("CURSORHUB_LOCK_HELPER") == "1" {
		runLockHelper(t)
		return
	}

	dir := t.TempDir()
	lockPath := filepath.Join(dir, "config.lock")
	markerPath := filepath.Join(dir, "marker")
	readyPath := filepath.Join(dir, "ready")
	lock, err := Acquire(lockPath)
	if err != nil {
		t.Fatalf("acquire parent lock: %v", err)
	}

	command := exec.Command(os.Args[0], "-test.run=TestAcquireSerializesAnotherProcess")
	command.Env = append(os.Environ(),
		"CURSORHUB_LOCK_HELPER=1",
		"CURSORHUB_LOCK_PATH="+lockPath,
		"CURSORHUB_MARKER_PATH="+markerPath,
		"CURSORHUB_READY_PATH="+readyPath,
	)
	if err := command.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })

	waitForFile(t, readyPath)
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("helper crossed held OS lock: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("release parent lock: %v", err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("helper failed: %v", err)
	}
	if data, err := os.ReadFile(markerPath); err != nil || string(data) != "acquired" {
		t.Fatalf("helper marker = %q, err=%v", data, err)
	}
}

func runLockHelper(t *testing.T) {
	if err := os.WriteFile(os.Getenv("CURSORHUB_READY_PATH"), []byte("ready"), 0o600); err != nil {
		t.Fatalf("write ready marker: %v", err)
	}
	lock, err := Acquire(os.Getenv("CURSORHUB_LOCK_PATH"))
	if err != nil {
		t.Fatalf("helper acquire: %v", err)
	}
	defer func() { _ = lock.Release() }()
	if err := os.WriteFile(os.Getenv("CURSORHUB_MARKER_PATH"), []byte("acquired"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("helper did not reach lock attempt")
}

func TestAcquireFileOwnsIndependentHandle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owned.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := AcquireFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("release after caller close: %v", err)
	}
}

func TestReleaseFromAnotherGoroutineUnblocksAcquire(t *testing.T) {
	path := filepath.Join(t.TempDir(), "goroutine.lock")
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan *Lock, 1)
	failure := make(chan error, 1)
	go func() {
		lock, acquireErr := Acquire(path)
		if acquireErr != nil {
			failure <- acquireErr
			return
		}
		result <- lock
	}()
	select {
	case lock := <-result:
		lock.Release()
		t.Fatal("second acquire crossed held lock")
	case err := <-failure:
		t.Fatalf("second acquire failed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	released := make(chan error, 1)
	go func() { released <- first.Release() }()
	select {
	case err := <-released:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cross-goroutine release stayed blocked")
	}
	select {
	case lock := <-result:
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	case err := <-failure:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("second acquire stayed blocked after release")
	}
}

func TestReleaseIsConcurrentAndPanicSafe(t *testing.T) {
	want := errors.New("release panic")
	lock := &Lock{release: func() error { panic(want) }}
	var wait sync.WaitGroup
	errorsSeen := make(chan error, 8)
	for range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			errorsSeen <- lock.Release()
		}()
	}
	wait.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		if !errors.Is(err, want) {
			t.Fatalf("release error = %v", err)
		}
	}
	if err := (*Lock)(nil).Release(); err != nil {
		t.Fatalf("nil release: %v", err)
	}
	if err := (&Lock{}).Release(); err != nil {
		t.Fatalf("zero release: %v", err)
	}
}
