package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// InProcess runs the usage runtime inside the desktop process. It reuses the
// same composition as the background agent but drops the IPC server, the token
// file and the socket: the desktop no longer talks to a separate process, so a
// stale launchd job, a missing token, or a broken registration can no longer
// take the dashboard down.
//
// The leader lock is kept on purpose. A user upgrading from a build that still
// registered the LaunchAgent may briefly have both alive, and both would write
// the same SQLite database.
type InProcess struct {
	config    RunnerConfig
	watcher   *EventWatcher
	mu        sync.Mutex
	leader    *Leader
	runtime   *runningAgent
	started   bool
	stopped   bool
	startedAt time.Time
}

// ErrConverting 表示旧用量库正在转换成账本,完成后自动可用,不是故障。
var ErrConverting = errors.New("usage database is being converted")

// NewInProcess validates the composition an in-process runtime needs. Listen and
// LoadToken are deliberately not required.
func NewInProcess(config RunnerConfig) (*InProcess, error) {
	if config.Service == nil || config.Events == nil {
		return nil, fmt.Errorf("in-process usage runtime requires a service and event repository")
	}
	if config.Paths.Leader == "" {
		return nil, fmt.Errorf("in-process usage runtime leader path is required")
	}
	// composeUsageAgent 只填 Paths/Service/Events/Scheduler/Hooks,leader、prepare、
	// 时钟与超时原本由 NewRunner 补默认值;这里必须走同一套,否则桌面端启动即失败。
	applyRunnerDefaults(&config)
	watcher, err := NewEventWatcher(EventWatcherConfig{Repository: config.Events})
	if err != nil {
		return nil, err
	}
	return &InProcess{config: config, watcher: watcher}, nil
}

// Start acquires the leader lock and starts every lifecycle hook plus the
// scheduler. It returns once the runtime is serving, unlike Runner.Run which
// blocks for the process lifetime.
func (process *InProcess) Start(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("in-process usage runtime context is required")
	}
	process.mu.Lock()
	defer process.mu.Unlock()
	if process.started {
		return fmt.Errorf("in-process usage runtime may only be started once")
	}
	if err := process.config.Prepare(); err != nil {
		return fmt.Errorf("prepare usage storage: %w", err)
	}
	leader, err := process.config.AcquireLeader(process.config.Paths.Leader)
	if err != nil {
		return err
	}
	runtime := &runningAgent{scheduler: process.config.Scheduler, serveDone: make(chan error, 1)}
	if err := runtime.startComponents(ctx, process.config.Hooks, process.config.ShutdownTimeout); err != nil {
		return errors.Join(err, leader.Release())
	}
	process.leader, process.runtime = leader, runtime
	process.started, process.startedAt = true, process.config.Now().UTC()
	return nil
}

// Shutdown stops the scheduler and hooks, then releases the leader lock.
func (process *InProcess) Shutdown() error {
	process.mu.Lock()
	defer process.mu.Unlock()
	if !process.started || process.stopped {
		return nil
	}
	process.stopped = true
	var failures []error
	if process.runtime != nil {
		failures = append(failures, process.runtime.shutdown(process.config.ShutdownTimeout))
	}
	if process.leader != nil {
		failures = append(failures, process.leader.Release())
	}
	return errors.Join(failures...)
}

// Service exposes the usage operations the desktop bridge calls directly.
func (process *InProcess) Service() Service { return process.config.Service }

// WatchUsageEvents mirrors Client.WatchUsageEvents without the RPC hop.
func (process *InProcess) WatchUsageEvents(ctx context.Context, after string, wait time.Duration) (EventBatch, error) {
	if ctx == nil {
		return EventBatch{}, fmt.Errorf("usage event watch context is required")
	}
	if wait < 0 || wait > MaxEventWait {
		return EventBatch{}, fmt.Errorf("invalid usage event watch request")
	}
	return process.watcher.Watch(ctx, after, wait)
}
