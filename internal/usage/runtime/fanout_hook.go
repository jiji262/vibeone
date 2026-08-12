package runtime

import (
	"context"
	"errors"
	"sync"
	"time"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

const (
	defaultFanoutDrainTimeout   = 2 * time.Second
	defaultFanoutDrainInterval  = 25 * time.Millisecond
	defaultFanoutHealthInterval = 250 * time.Millisecond
)

type RuntimeFanoutSpool interface {
	otel.FanoutSpool
	PendingCount() (int64, error)
	Close() error
}

type FanoutDrain func(context.Context, otel.FanoutSpool) error

type FanoutHookConfig struct {
	OpenSpool         func() (RuntimeFanoutSpool, error)
	Run               func(context.Context, otel.FanoutSpool)
	Drain             FanoutDrain
	Health            *RuntimeHealth
	FinalDrainTimeout time.Duration
	DrainInterval     time.Duration
	HealthInterval    time.Duration
}
type FanoutHook struct {
	config             FanoutHookConfig
	worker             backgroundWorker
	healthWorker       backgroundWorker
	spool              RuntimeFanoutSpool
	mu                 sync.Mutex
	closed, finalizing bool
}

func NewFanoutHook(config FanoutHookConfig) (*FanoutHook, error) {
	if config.Run == nil || config.Drain == nil {
		return nil, errors.New("fanout hook requires worker and drain")
	}
	if config.OpenSpool == nil {
		config.OpenSpool = func() (RuntimeFanoutSpool, error) { return realtime.OpenFanoutSpool() }
	}
	if config.Health == nil {
		config.Health = NewRuntimeHealth()
	}
	if config.FinalDrainTimeout <= 0 {
		config.FinalDrainTimeout = defaultFanoutDrainTimeout
	}
	if config.DrainInterval <= 0 {
		config.DrainInterval = defaultFanoutDrainInterval
	}
	if config.HealthInterval <= 0 {
		config.HealthInterval = defaultFanoutHealthInterval
	}
	return &FanoutHook{config: config}, nil
}
func (hook *FanoutHook) Start(ctx context.Context) error {
	spool, err := hook.config.OpenSpool()
	if err != nil {
		return safeHookError("open fanout spool", err)
	}
	hook.spool = spool
	_, _ = hook.refreshFanoutBacklog()
	if err := hook.worker.start(ctx, func(runCtx context.Context) error {
		hook.config.Run(runCtx, spool)
		_, err := hook.refreshFanoutBacklog()
		return err
	}); err != nil {
		_ = spool.Close()
		return err
	}
	if err := hook.healthWorker.start(ctx, hook.refreshFanoutLoop); err != nil {
		hook.worker.cancelRun()
		_ = spool.Close()
		return err
	}
	return nil
}
func (hook *FanoutHook) Shutdown(ctx context.Context) error {
	hook.mu.Lock()
	defer hook.mu.Unlock()
	if hook.closed {
		return nil
	}
	if err := hook.worker.shutdown(ctx); err != nil {
		_ = hook.stopHealthWorker(ctx)
		hook.scheduleFinalizerLocked()
		return err
	}
	if err := hook.stopHealthWorker(ctx); err != nil {
		return err
	}
	return hook.drainAndClose(ctx, false)
}

func (hook *FanoutHook) stopHealthWorker(ctx context.Context) error {
	return hook.healthWorker.shutdown(ctx)
}
func (hook *FanoutHook) refreshFanoutLoop(ctx context.Context) error {
	for {
		if _, err := hook.refreshFanoutBacklog(); err != nil {
			hook.config.Health.setFailure("fanout_pending_count_failed")
		}
		if !waitInterval(ctx, hook.config.HealthInterval) {
			return nil
		}
	}
}
func (hook *FanoutHook) finalDrainContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, hook.config.FinalDrainTimeout)
}
func (hook *FanoutHook) drainAndClose(ctx context.Context, closeOnError bool) error {
	drainCtx, cancel := hook.finalDrainContext(ctx)
	defer cancel()
	drainErr := hook.drainUntilEmpty(drainCtx)
	_, refreshErr := hook.refreshFanoutBacklog()
	if (drainErr != nil || refreshErr != nil) && !closeOnError {
		return errors.Join(drainErr, refreshErr)
	}
	closeErr := hook.spool.Close()
	if closeErr != nil {
		hook.config.Health.setFailure("fanout_spool_close_failed")
	} else {
		hook.closed = true
		hook.config.Health.clearFailure("fanout_spool_close_failed")
	}
	return errors.Join(drainErr, refreshErr, closeErr)
}
func (hook *FanoutHook) scheduleFinalizerLocked() {
	if hook.finalizing {
		return
	}
	hook.finalizing = true
	go func() {
		_ = hook.worker.wait(context.Background())
		hook.healthWorker.cancelRun()
		_ = hook.healthWorker.wait(context.Background())
		hook.mu.Lock()
		defer hook.mu.Unlock()
		if !hook.closed {
			_ = hook.drainAndClose(context.Background(), true)
		}
	}()
}
func (hook *FanoutHook) drainUntilEmpty(ctx context.Context) error {
	for {
		if err := hook.config.Drain(ctx, hook.spool); err != nil {
			return err
		}
		pending, err := hook.refreshFanoutBacklog()
		if err != nil || pending == 0 {
			return err
		}
		if !waitInterval(ctx, hook.config.DrainInterval) {
			return ctx.Err()
		}
	}
}
func (hook *FanoutHook) refreshFanoutBacklog() (int64, error) {
	if hook.spool == nil {
		return 0, nil
	}
	pending, err := hook.spool.PendingCount()
	if err == nil {
		hook.config.Health.setFanoutBacklog(pending)
		hook.config.Health.clearFailure("fanout_pending_count_failed")
	}
	return pending, err
}
