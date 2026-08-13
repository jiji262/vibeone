package app

import (
	"context"
	"os"
	"testing"
	"time"
)

// startInProcessUsageRuntime is the real production wiring, and every test so
// far injected a stub in its place. Two startup failures shipped through that
// gap in one day: a LaunchAgent path launchd refused, and a RunnerConfig whose
// leader/prepare defaults were never applied. This exercises the actual path
// against a throwaway HOME so the composition cannot rot again.
func TestProductionInProcessUsageRuntimeStartsAndStops(t *testing.T) {
	// sun_path is 104 bytes on macOS, so the leader/socket root must stay short.
	home, err := os.MkdirTemp("/tmp", "cu-rt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CURSORHUB_USAGE_TEST_HOME", home)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	runtime, err := startInProcessUsageRuntime(ctx)
	if err != nil {
		t.Fatalf("production in-process runtime failed to start: %v", err)
	}
	if runtime.Service() == nil {
		t.Fatal("in-process runtime exposes no service")
	}
	if _, err := runtime.WatchUsageEvents(ctx, "0", 0); err != nil {
		t.Fatalf("in-process event watch failed: %v", err)
	}
	if err := runtime.Shutdown(); err != nil {
		t.Fatalf("in-process runtime shutdown failed: %v", err)
	}
}
