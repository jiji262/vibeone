package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

const defaultShutdownTimeout = 10 * time.Second

type LifecycleHook interface {
	Start(context.Context) error
	Shutdown(context.Context) error
}

// ShutdownPreparer 是可选的 hook 能力:关停一开始(关 IPC server、停 scheduler 之前)
// 被调用,用来叫停会占住全局写锁的后台工作,免得后面的关停步骤排在它后面。
// 只能做不阻塞的事;真正的收尾仍在 Shutdown 里。
type ShutdownPreparer interface {
	PrepareShutdown()
}

type SchedulerLifecycle interface {
	Start(context.Context) (ScanSubmission, error)
	Shutdown(context.Context) error
}

type RunnerConfig struct {
	Paths           IPCPaths
	Service         Service
	Events          EventRepository
	Scheduler       SchedulerLifecycle
	Hooks           []LifecycleHook
	Listen          func(IPCPaths) (net.Listener, error)
	LoadToken       func(IPCPaths) (string, error)
	AcquireLeader   func(string) (*Leader, error)
	Prepare         func() error
	Now             func() time.Time
	ShutdownTimeout time.Duration
}

type Runner struct {
	config    RunnerConfig
	mu        sync.Mutex
	running   bool
	startedAt time.Time
}

func NewRunner(config RunnerConfig) (*Runner, error) {
	if config.Service == nil || config.Events == nil {
		return nil, fmt.Errorf("usage runner service and event repository are required")
	}
	if err := config.Paths.validateEndpoint(); err != nil {
		return nil, err
	}
	if err := config.Paths.validateToken(); err != nil {
		return nil, err
	}
	if config.Paths.Leader == "" {
		return nil, fmt.Errorf("usage runner leader path is required")
	}
	applyRunnerDefaults(&config)
	config.Hooks = append([]LifecycleHook(nil), config.Hooks...)
	for _, hook := range config.Hooks {
		if hook == nil {
			return nil, fmt.Errorf("usage runner hook is nil")
		}
	}
	return &Runner{config: config}, nil
}

func applyRunnerDefaults(config *RunnerConfig) {
	if config.Listen == nil {
		config.Listen = ListenIPC
	}
	if config.LoadToken == nil {
		config.LoadToken = LoadOrCreateIPCToken
	}
	if config.AcquireLeader == nil {
		config.AcquireLeader = acquireLeader
	}
	if config.Prepare == nil {
		config.Prepare = appdata.EnsureAssistantHome
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.ShutdownTimeout <= 0 {
		config.ShutdownTimeout = defaultShutdownTimeout
	}
}

func (runner *Runner) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("usage runner context is required")
	}
	if !runner.markStarted() {
		return fmt.Errorf("usage runner may only be started once")
	}
	if err := runner.config.Prepare(); err != nil {
		runner.markStopped()
		return fmt.Errorf("prepare usage agent storage: %w", err)
	}
	leader, err := runner.config.AcquireLeader(runner.config.Paths.Leader)
	if err != nil {
		runner.markStopped()
		return err
	}
	runtime, err := runner.startRuntime(ctx)
	if err != nil {
		runner.markStopped()
		return errors.Join(err, leader.Release())
	}
	runner.setRunning(true)
	err = runtime.wait(ctx)
	shutdownErr := runtime.shutdown(runner.config.ShutdownTimeout)
	runner.markStopped()
	releaseErr := leader.Release()
	if err != nil && !errors.Is(err, context.Canceled) {
		return errors.Join(err, shutdownErr, releaseErr)
	}
	return errors.Join(shutdownErr, releaseErr)
}

type runningAgent struct {
	server    *Server
	listener  net.Listener
	scheduler SchedulerLifecycle
	hooks     []LifecycleHook
	serveDone chan error
}

func (runner *Runner) startRuntime(ctx context.Context) (*runningAgent, error) {
	token, err := runner.config.LoadToken(runner.config.Paths)
	if err != nil {
		return nil, err
	}
	listener, err := runner.config.Listen(runner.config.Paths)
	if err != nil {
		return nil, err
	}
	server, err := NewServer(ServerConfig{Service: runner.config.Service, Events: runner.config.Events, Token: token, Now: runner.config.Now, Context: ctx})
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	runtime := &runningAgent{server: server, listener: listener, scheduler: runner.config.Scheduler, serveDone: make(chan error, 1)}
	if err := runtime.startComponents(ctx, runner.config.Hooks, runner.config.ShutdownTimeout); err != nil {
		_ = listener.Close()
		return nil, err
	}
	go func() { runtime.serveDone <- server.Serve(listener) }()
	return runtime, nil
}

func (runtime *runningAgent) startComponents(ctx context.Context, hooks []LifecycleHook, timeout time.Duration) error {
	for _, hook := range hooks {
		runtime.hooks = append(runtime.hooks, hook)
		if err := hook.Start(ctx); err != nil {
			return errors.Join(fmt.Errorf("start usage runtime hook: %w", err), cleanupStarted(runtime, timeout, false))
		}
	}
	if runtime.scheduler != nil {
		if _, err := runtime.scheduler.Start(ctx); err != nil {
			return errors.Join(fmt.Errorf("start usage scheduler: %w", err), cleanupStarted(runtime, timeout, true))
		}
	}
	return nil
}

func cleanupStarted(runtime *runningAgent, timeout time.Duration, stopScheduler bool) error {
	prepareShutdown(runtime.hooks)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var failures []error
	if stopScheduler && runtime.scheduler != nil {
		if err := runtime.scheduler.Shutdown(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	if err := shutdownHooks(ctx, runtime.hooks); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (runtime *runningAgent) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-runtime.serveDone:
		return err
	}
}

func (runtime *runningAgent) shutdown(timeout time.Duration) error {
	prepareShutdown(runtime.hooks)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var failures []error
	// 进程内运行时复用同一套关停流程,但没有 IPC server 与 listener。
	if runtime.server != nil {
		if err := runtime.server.Shutdown(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	if runtime.scheduler != nil {
		if err := runtime.scheduler.Shutdown(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	if err := shutdownHooks(ctx, runtime.hooks); err != nil {
		failures = append(failures, err)
	}
	if runtime.listener != nil {
		_ = runtime.listener.Close()
	}
	return errors.Join(failures...)
}

// prepareShutdown 在关 IPC server、停 scheduler 之前通知各 hook 叫停后台工作。
func prepareShutdown(hooks []LifecycleHook) {
	for _, hook := range hooks {
		if preparer, ok := hook.(ShutdownPreparer); ok {
			preparer.PrepareShutdown()
		}
	}
}

func shutdownHooks(ctx context.Context, hooks []LifecycleHook) error {
	var failures []error
	for index := len(hooks) - 1; index >= 0; index-- {
		if err := hooks[index].Shutdown(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (runner *Runner) Health() usage.AgentHealth {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return usage.AgentHealth{ID: "vibeone-usage-agent", Running: runner.running, IPCConnected: runner.running, EventConnected: runner.running, Recoverable: true, LastStartedAt: runner.startedAt}
}

func (runner *Runner) markStarted() bool {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if !runner.startedAt.IsZero() {
		return false
	}
	runner.startedAt = runner.config.Now().UTC()
	return true
}

func (runner *Runner) setRunning(running bool) {
	runner.mu.Lock()
	runner.running = running
	runner.mu.Unlock()
}
func (runner *Runner) markStopped() { runner.setRunning(false) }
