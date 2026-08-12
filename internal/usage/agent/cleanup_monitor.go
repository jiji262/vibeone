package agent

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const defaultOrphanCheckInterval = 5 * time.Minute

// OrphanMonitor is a runner hook that periodically removes stale registration.
type OrphanMonitor struct {
	Cleanup  *Cleanup
	Interval time.Duration
	done     chan struct{}
	cancel   context.CancelFunc
	mu       sync.Mutex
	lastErr  error
}

func (monitor *OrphanMonitor) Start(ctx context.Context) error {
	if monitor == nil || monitor.Cleanup == nil || monitor.done != nil || ctx == nil {
		return fmt.Errorf("usage orphan monitor is not configured")
	}
	interval := monitor.Interval
	if interval <= 0 {
		interval = defaultOrphanCheckInterval
	}
	workerCtx, cancel := context.WithCancel(ctx)
	monitor.cancel, monitor.done = cancel, make(chan struct{})
	go monitor.run(workerCtx, interval)
	return nil
}

func (monitor *OrphanMonitor) run(ctx context.Context, interval time.Duration) {
	defer close(monitor.done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			removed, err := monitor.Cleanup.CleanupOrphan(ctx)
			monitor.setLastError(err)
			if removed {
				return
			}
		}
	}
}

func (monitor *OrphanMonitor) LastError() error {
	if monitor == nil {
		return nil
	}
	monitor.mu.Lock()
	defer monitor.mu.Unlock()
	return monitor.lastErr
}

func (monitor *OrphanMonitor) setLastError(err error) {
	monitor.mu.Lock()
	monitor.lastErr = err
	monitor.mu.Unlock()
}

func (monitor *OrphanMonitor) Shutdown(ctx context.Context) error {
	if monitor == nil || monitor.cancel == nil || monitor.done == nil {
		return nil
	}
	monitor.cancel()
	select {
	case <-monitor.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
