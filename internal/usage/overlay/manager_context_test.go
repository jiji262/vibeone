package overlay

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/filelock"
)

func TestManagerContextOperationsCancelBlockedSourceLock(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	held, err := filelock.Acquire(paths.ClaudeLock)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	operations := map[string]func(context.Context) error{
		"enable":  func(ctx context.Context) error { return manager.EnableContext(ctx, Claude) },
		"disable": func(ctx context.Context) error { return manager.DisableContext(ctx, Claude) },
		"inspect": func(ctx context.Context) error {
			_, inspectErr := manager.IsEnabledContext(ctx, Claude)
			return inspectErr
		},
	}
	for name, operation := range operations {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
			defer cancel()
			started := time.Now()
			err := operation(ctx)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("blocked operation error = %v", err)
			}
			if elapsed := time.Since(started); elapsed >= 150*time.Millisecond {
				t.Fatalf("blocked operation ignored context for %s", elapsed)
			}
		})
	}
}

func TestManagerContextOperationsRejectNilContext(t *testing.T) {
	manager, _ := newTestManager(t, nil)
	if err := manager.EnableContext(nil, Claude); err == nil {
		t.Fatal("nil manager context accepted")
	}
	if _, err := manager.IsEnabledContext(nil, Claude); err == nil {
		t.Fatal("nil manager inspect context accepted")
	}
}
