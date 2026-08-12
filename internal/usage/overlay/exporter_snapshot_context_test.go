package overlay

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/filelock"
)

func TestReadOriginalConfigContextCancelsLockWait(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	held, err := filelock.Acquire(paths.ClaudeLock)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	release := time.AfterFunc(300*time.Millisecond, func() { _ = held.Release() })
	defer release.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = manager.ReadOriginalConfigContext(ctx, Claude)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lock wait error = %v", err)
	}
	if elapsed := time.Since(started); elapsed >= 150*time.Millisecond {
		t.Fatalf("lock wait ignored context for %s", elapsed)
	}
}
