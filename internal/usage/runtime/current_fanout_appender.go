package runtime

import (
	"context"
	"errors"
	"sync"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

var (
	ErrCurrentFanoutAppenderUnavailable = errors.New("current fanout appender unavailable")
	ErrCurrentFanoutAppenderActive      = errors.New("current fanout appender already active")
)

// CurrentFanoutAppender routes historical planners to the live OTel generation.
type CurrentFanoutAppender struct {
	mu       sync.Mutex
	current  otel.FanoutAppender
	inflight int
	drained  chan struct{}
}

func NewCurrentFanoutAppender() *CurrentFanoutAppender { return &CurrentFanoutAppender{} }

// Bind exposes one live generation only after its fanout worker has started.
func (appender *CurrentFanoutAppender) Bind(current otel.FanoutAppender) error {
	if current == nil {
		return ErrCurrentFanoutAppenderUnavailable
	}
	appender.mu.Lock()
	defer appender.mu.Unlock()
	if appender.current != nil || appender.inflight != 0 {
		return ErrCurrentFanoutAppenderActive
	}
	appender.current, appender.drained = current, nil
	return nil
}

func (appender *CurrentFanoutAppender) Append(
	ctx context.Context, record realtime.FanoutRecord,
) error {
	current, err := appender.acquire()
	if err != nil {
		return err
	}
	defer appender.release()
	return current.Append(ctx, record)
}

func (appender *CurrentFanoutAppender) acquire() (otel.FanoutAppender, error) {
	appender.mu.Lock()
	defer appender.mu.Unlock()
	if appender.current == nil {
		return nil, ErrCurrentFanoutAppenderUnavailable
	}
	appender.inflight++
	return appender.current, nil
}

func (appender *CurrentFanoutAppender) release() {
	appender.mu.Lock()
	defer appender.mu.Unlock()
	appender.inflight--
	if appender.current == nil && appender.inflight == 0 && appender.drained != nil {
		close(appender.drained)
		appender.drained = nil
	}
}

// Unbind fences new appends and waits for leases held by the old generation.
func (appender *CurrentFanoutAppender) Unbind(ctx context.Context) error {
	if ctx == nil {
		return errors.New("current fanout unbind context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	drained := appender.beginUnbind()
	if drained == nil {
		return nil
	}
	select {
	case <-drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (appender *CurrentFanoutAppender) beginUnbind() <-chan struct{} {
	appender.mu.Lock()
	defer appender.mu.Unlock()
	appender.current = nil
	if appender.inflight == 0 {
		return nil
	}
	if appender.drained == nil {
		appender.drained = make(chan struct{})
	}
	return appender.drained
}

var _ otel.FanoutAppender = (*CurrentFanoutAppender)(nil)
