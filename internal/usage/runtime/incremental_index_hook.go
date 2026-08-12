package runtime

import (
	"context"
	"errors"
	"sync"
)

// IncrementalIndexHook owns restart recovery for durable search jobs.
type IncrementalIndexHook struct {
	indexer *IncrementalIndexer
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewIncrementalIndexHook(indexer *IncrementalIndexer) (*IncrementalIndexHook, error) {
	if indexer == nil {
		return nil, errors.New("usage incremental index hook requires an indexer")
	}
	return &IncrementalIndexHook{indexer: indexer}, nil
}

func (hook *IncrementalIndexHook) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage incremental index hook context is required")
	}
	hook.mu.Lock()
	defer hook.mu.Unlock()
	if hook.done != nil {
		return errors.New("usage incremental index hook already started")
	}
	drainCtx, cancel := context.WithCancel(ctx)
	hook.cancel, hook.done = cancel, make(chan struct{})
	go func() {
		defer close(hook.done)
		_ = hook.indexer.DrainPending(drainCtx)
	}()
	return nil
}

func (hook *IncrementalIndexHook) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage incremental index hook context is required")
	}
	hook.mu.Lock()
	cancel, done := hook.cancel, hook.done
	hook.mu.Unlock()
	if done == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
