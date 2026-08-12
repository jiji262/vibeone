package runtime

import (
	"context"
	"errors"
	"sync"
	"time"
)

type backgroundWorker struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (worker *backgroundWorker) start(parent context.Context, run func(context.Context) error) error {
	if parent == nil {
		return errors.New("usage runtime worker context is required")
	}
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if worker.done != nil {
		return errors.New("usage runtime hook already started")
	}
	ctx, cancel := context.WithCancel(parent)
	worker.cancel, worker.done = cancel, make(chan struct{})
	go func() {
		err := run(ctx)
		worker.mu.Lock()
		worker.err = err
		close(worker.done)
		worker.mu.Unlock()
	}()
	return nil
}
func (worker *backgroundWorker) shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage runtime shutdown context is required")
	}
	worker.mu.Lock()
	if worker.done == nil {
		worker.mu.Unlock()
		return nil
	}
	cancel, done := worker.cancel, worker.done
	worker.mu.Unlock()
	cancel()
	select {
	case <-done:
		worker.mu.Lock()
		defer worker.mu.Unlock()
		return worker.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func waitInterval(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
func (worker *backgroundWorker) wait(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage runtime shutdown context is required")
	}
	worker.mu.Lock()
	done := worker.done
	worker.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		worker.mu.Lock()
		defer worker.mu.Unlock()
		return worker.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (worker *backgroundWorker) cancelRun() {
	worker.mu.Lock()
	cancel := worker.cancel
	worker.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
