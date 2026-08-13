package agent

import (
	"context"
	"testing"
)

// composeUsageAgent only fills Paths/Service/Events/Scheduler/Hooks; the
// leader, prepare, clock and timeout defaults used to be applied by NewRunner.
// NewInProcess must fill them too, otherwise the desktop fails at startup with
// "in-process usage runtime requires leader and prepare hooks".
func TestNewInProcessAppliesTheSameDefaultsAsNewRunner(t *testing.T) {
	paths := IPCPaths{Endpoint: "/tmp/cu-inprocess.sock", Token: "/tmp/cu-inprocess.token",
		Leader: "/tmp/cu-inprocess.lock"}
	runtime, err := NewInProcess(RunnerConfig{
		Paths: paths, Service: stubInProcessService{}, Events: stubInProcessEvents{},
	})
	if err != nil {
		t.Fatalf("NewInProcess() with a composed config failed: %v", err)
	}
	if runtime.config.AcquireLeader == nil || runtime.config.Prepare == nil {
		t.Fatal("in-process runtime did not fill the leader/prepare defaults")
	}
	if runtime.config.Now == nil || runtime.config.ShutdownTimeout <= 0 {
		t.Fatal("in-process runtime did not fill the clock/timeout defaults")
	}
}

func TestNewInProcessStillRequiresALeaderPath(t *testing.T) {
	_, err := NewInProcess(RunnerConfig{Service: stubInProcessService{}, Events: stubInProcessEvents{}})
	if err == nil {
		t.Fatal("NewInProcess() accepted a config without a leader path")
	}
}

type stubInProcessService struct{ Service }

type stubInProcessEvents struct{}

func (stubInProcessEvents) ListUsageEvents(context.Context, int64, int) ([]PersistedEvent, error) {
	return nil, nil
}
