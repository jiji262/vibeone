package agent

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type hookStub struct {
	mu      sync.Mutex
	started int
	stopped int
}

func (hook *hookStub) Start(context.Context) error {
	hook.mu.Lock()
	defer hook.mu.Unlock()
	hook.started++
	return nil
}
func (hook *hookStub) Shutdown(context.Context) error {
	hook.mu.Lock()
	defer hook.mu.Unlock()
	hook.stopped++
	return nil
}

type schedulerStub struct{ hookStub }

func (scheduler *schedulerStub) Start(context.Context) (ScanSubmission, error) {
	scheduler.hookStub.Start(context.Background())
	return ScanSubmission{}, nil
}

type failingScheduler struct{ schedulerStub }

func (scheduler *failingScheduler) Start(context.Context) (ScanSubmission, error) {
	scheduler.hookStub.Start(context.Background())
	return ScanSubmission{}, errors.New("partial scheduler start")
}

func TestRunnerOwnsLeaderAndShutsComponentsDown(t *testing.T) {
	directory := t.TempDir()
	paths := IPCPaths{Endpoint: filepath.Join(directory, "usage.sock"), Token: filepath.Join(directory, "token"), Leader: filepath.Join(directory, "leader")}
	scheduler, hook := &schedulerStub{}, &hookStub{}
	listen := func(IPCPaths) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }
	loadToken := func(IPCPaths) (string, error) { return strings.Repeat("c", 43), nil }
	prepare := func() error { return nil }
	runner, err := NewRunner(RunnerConfig{Paths: paths, Service: &serviceStub{}, Events: &eventRepositoryStub{}, Scheduler: scheduler, Hooks: []LifecycleHook{hook}, Listen: listen, LoadToken: loadToken, Prepare: prepare})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	waitForRunner(t, runner, done)
	second, err := NewRunner(RunnerConfig{Paths: paths, Service: &serviceStub{}, Events: &eventRepositoryStub{}, Listen: listen, LoadToken: loadToken, Prepare: prepare})
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Run(context.Background()); !errors.Is(err, ErrLeaderAlreadyRunning) {
		t.Fatalf("second runner error = %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not shut down")
	}
	if scheduler.stopped != 1 || hook.stopped != 1 {
		t.Fatalf("shutdown counts scheduler=%d hook=%d", scheduler.stopped, hook.stopped)
	}
}

func TestRunnerPreparesStorageBeforeAcquiringLeader(t *testing.T) {
	prepared := false
	runner, err := NewRunner(RunnerConfig{
		Paths:   IPCPaths{Endpoint: "endpoint", Token: "token", Leader: "leader"},
		Service: &serviceStub{}, Events: &eventRepositoryStub{},
		Prepare: func() error { prepared = true; return nil },
		AcquireLeader: func(string) (*Leader, error) {
			if !prepared {
				t.Fatal("leader acquired before storage preparation")
			}
			return nil, errors.New("stop after leader")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = runner.Run(context.Background())
	if err == nil || !prepared || !strings.Contains(err.Error(), "stop after leader") {
		t.Fatalf("prepare result = prepared:%v err:%v", prepared, err)
	}
}

func TestStartComponentsCleansPartiallyStartedScheduler(t *testing.T) {
	scheduler, hook := &failingScheduler{}, &hookStub{}
	runtime := &runningAgent{scheduler: scheduler}
	err := runtime.startComponents(context.Background(), []LifecycleHook{hook}, time.Second)
	if err == nil || scheduler.stopped != 1 || hook.stopped != 1 {
		t.Fatalf("partial start cleanup scheduler=%d hook=%d err=%v", scheduler.stopped, hook.stopped, err)
	}
}

func waitForRunner(t *testing.T, runner *Runner, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("usage runner stopped before listen: %v", err)
		default:
		}
		if runner.Health().Running {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("usage runner did not start")
}
