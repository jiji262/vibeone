package agent

import (
	"context"
	"errors"
	"time"

	"cursor/internal/usage"
)

const (
	defaultScanInterval        = 30 * time.Minute
	defaultStartCleanupTimeout = 100 * time.Millisecond
)

type SchedulerTicker interface {
	Chan() <-chan time.Time
	Reset(time.Duration)
	Stop()
}

type SchedulerConfig struct {
	Scanner            Scanner
	Interval           time.Duration
	BackfillDays       int
	CleanupTimeout     time.Duration
	TickerFactory      func(time.Duration) SchedulerTicker
	Now                func() time.Time
	afterInitialSubmit func()
}

type ScheduleSettings struct {
	Interval     time.Duration
	BackfillDays int
}

func NewScheduler(config SchedulerConfig) (*Scheduler, error) {
	if config.Scanner == nil {
		return nil, errors.New("usage scheduler requires a scanner")
	}
	if config.Interval < 0 || config.BackfillDays < 0 || config.CleanupTimeout < 0 {
		return nil, errors.New("usage scheduler settings cannot be negative")
	}
	if config.Interval == 0 {
		config.Interval = defaultScanInterval
	}
	if config.BackfillDays == 0 {
		config.BackfillDays = usage.DefaultBackfillDays
	}
	if config.CleanupTimeout == 0 {
		config.CleanupTimeout = defaultStartCleanupTimeout
	}
	if config.TickerFactory == nil {
		config.TickerFactory = newRealTicker
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Scheduler{config: config, watchedRecent: make(map[string]struct{}), done: make(chan struct{})}, nil
}

func (scheduler *Scheduler) Reconfigure(settings ScheduleSettings) error {
	if err := validateScheduleSettings(settings); err != nil {
		return err
	}
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	return scheduler.applyScheduleLocked(settings)
}

func (scheduler *Scheduler) SetInterval(interval time.Duration) error {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	settings := ScheduleSettings{Interval: interval, BackfillDays: scheduler.config.BackfillDays}
	if err := validateScheduleSettings(settings); err != nil {
		return err
	}
	return scheduler.applyScheduleLocked(settings)
}

func (scheduler *Scheduler) SetBackfillDays(days int) error {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	settings := ScheduleSettings{Interval: scheduler.config.Interval, BackfillDays: days}
	if err := validateScheduleSettings(settings); err != nil {
		return err
	}
	return scheduler.applyScheduleLocked(settings)
}

func validateScheduleSettings(settings ScheduleSettings) error {
	if settings.Interval <= 0 || settings.BackfillDays < 0 {
		return errors.New("usage scan interval must be positive and backfill days non-negative")
	}
	return nil
}

func (scheduler *Scheduler) applyScheduleLocked(settings ScheduleSettings) error {
	if scheduler.stopped || scheduler.ctx != nil && scheduler.ctx.Err() != nil {
		return ErrSchedulerStopped
	}
	intervalChanged := settings.Interval != scheduler.config.Interval
	scheduler.config.Interval = settings.Interval
	scheduler.config.BackfillDays = settings.BackfillDays
	if scheduler.ticker != nil && intervalChanged {
		scheduler.ticker.Reset(settings.Interval)
	}
	return nil
}

func (scheduler *Scheduler) stopTickerLocked() {
	scheduler.stopTickerOnce.Do(func() {
		if scheduler.ticker != nil {
			scheduler.ticker.Stop()
		}
	})
}

func awaitDone(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return nil
	}
}

type realTicker struct{ ticker *time.Ticker }

func newRealTicker(interval time.Duration) SchedulerTicker {
	return &realTicker{ticker: time.NewTicker(interval)}
}

func (ticker *realTicker) Chan() <-chan time.Time       { return ticker.ticker.C }
func (ticker *realTicker) Reset(interval time.Duration) { ticker.ticker.Reset(interval) }
func (ticker *realTicker) Stop()                        { ticker.ticker.Stop() }
