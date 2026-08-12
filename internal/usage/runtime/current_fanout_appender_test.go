package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func TestCurrentFanoutAppenderRequiresBoundGeneration(t *testing.T) {
	appender := NewCurrentFanoutAppender()
	err := appender.Append(context.Background(), realtime.FanoutRecord{FanoutID: "unbound"})
	if !errors.Is(err, ErrCurrentFanoutAppenderUnavailable) {
		t.Fatalf("unbound Append() = %v", err)
	}
}

func TestCurrentFanoutAppenderUnbindHonorsDeadlineAndCanRetry(t *testing.T) {
	target := &blockingFanoutAppender{entered: make(chan struct{}), release: make(chan struct{})}
	appender := NewCurrentFanoutAppender()
	if err := appender.Bind(target); err != nil {
		t.Fatal(err)
	}
	appendDone := make(chan error, 1)
	go func() {
		appendDone <- appender.Append(context.Background(), realtime.FanoutRecord{FanoutID: "current"})
	}()
	<-target.entered
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := appender.Unbind(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Unbind(timeout) = %v", err)
	}
	if err := appender.Append(context.Background(), realtime.FanoutRecord{FanoutID: "late"}); !errors.Is(err, ErrCurrentFanoutAppenderUnavailable) {
		t.Fatalf("Append() during unbind = %v", err)
	}
	close(target.release)
	if err := <-appendDone; err != nil {
		t.Fatal(err)
	}
	if err := appender.Unbind(context.Background()); err != nil {
		t.Fatalf("Unbind(retry) = %v", err)
	}
	next := &blockingFanoutAppender{}
	if err := appender.Bind(next); err != nil {
		t.Fatalf("Bind(next) = %v", err)
	}
	if err := appender.Append(context.Background(), realtime.FanoutRecord{FanoutID: "next"}); err != nil {
		t.Fatal(err)
	}
	if next.calls != 1 {
		t.Fatalf("next generation calls = %d", next.calls)
	}
}

type blockingFanoutAppender struct {
	mu               sync.Mutex
	calls            int
	entered, release chan struct{}
}

func (appender *blockingFanoutAppender) Append(_ context.Context, _ realtime.FanoutRecord) error {
	appender.mu.Lock()
	appender.calls++
	appender.mu.Unlock()
	if appender.entered != nil {
		close(appender.entered)
		<-appender.release
	}
	return nil
}
