package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Replacing CursorHub.app in place leaves launchd's agent process running the
// previous binary: applyInstall sees a matching registration and returns on the
// fast path, so the stale agent keeps serving old RPC behaviour until logout.
// Reconcile must notice the executable changed and restart it.
func TestReconcileRestartsAgentAfterExecutableReplacement(t *testing.T) {
	home := isolateAgentTestHome(t)
	executable := filepath.Join(home, "CursorHub")
	writeTestExecutable(t, executable, "build-one")

	platform := &fakePlatformInstaller{present: true}
	cleanup := restartTestCleanup(t, platform, executable)

	if err := cleanup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if platform.restarted != 1 {
		t.Fatalf("first reconcile restarts = %d, want 1 (no receipt yet)", platform.restarted)
	}

	if err := cleanup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if platform.restarted != 1 {
		t.Fatalf("unchanged executable restarted again: %d", platform.restarted)
	}

	writeTestExecutable(t, executable, "build-two-is-longer")
	if err := cleanup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if platform.restarted != 2 {
		t.Fatalf("replaced executable restarts = %d, want 2", platform.restarted)
	}
}

func TestReconcileDoesNotRestartWhenAgentIsDisabled(t *testing.T) {
	home := isolateAgentTestHome(t)
	executable := filepath.Join(home, "CursorHub")
	writeTestExecutable(t, executable, "build-one")

	platform := &fakePlatformInstaller{present: true}
	cleanup := restartTestCleanup(t, platform, executable)
	if err := cleanup.SetEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if platform.restarted != 0 {
		t.Fatalf("disabled reconcile restarted the agent %d times", platform.restarted)
	}
}

func restartTestCleanup(t *testing.T, platform *fakePlatformInstaller, executable string) *Cleanup {
	t.Helper()
	cleanup := cleanupForTest(t, platform, OverlayRestoreFunc(func(context.Context) error { return nil }))
	cleanup.installer.executable = func() (string, error) { return executable, nil }
	cleanup.registeredExecutable = func() (string, error) { return executable, nil }
	return cleanup
}

func writeTestExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	// 保证 mtime 变化可见，避免同秒写入被判为未变。
	stamp := time.Now().Add(time.Duration(len(content)) * time.Second)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}
