package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// useShortUsageHome 换到一个临时主目录。sun_path is 104 bytes on macOS, so the leader/socket root must stay short.
func useShortUsageHome(t *testing.T) {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "cu-rt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VIBEONE_USAGE_TEST_HOME", home)
}

// startInProcessUsageRuntime is the real production wiring, and every test so
// far injected a stub in its place. Two startup failures shipped through that
// gap in one day: a LaunchAgent path launchd refused, and a RunnerConfig whose
// leader/prepare defaults were never applied. This exercises the actual path
// against a throwaway HOME so the composition cannot rot again.
func TestProductionInProcessUsageRuntimeStartsAndStops(t *testing.T) {
	useShortUsageHome(t)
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

// 升级后的第一次启动走完整条生产路径:后台转换、提示可删的旧库、确认后删除。
func TestProductionRuntimeConvertsThenRemovesLegacyDatabase(t *testing.T) {
	useShortUsageHome(t)
	createLegacyUsageDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	runtime, err := startInProcessUsageRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Shutdown() })
	health, err := runtime.Service().GetHealth(ctx)
	if err != nil || health.Storage.LegacyDatabaseBytes == 0 {
		t.Fatalf("storage after conversion = %#v, %v", health.Storage, err)
	}
	removal, err := runtime.Service().RemoveLegacyDatabase(ctx)
	if err != nil || removal.Changed || removal.FreedBytes != health.Storage.LegacyDatabaseBytes {
		t.Fatalf("removal = %#v, %v; want %d bytes freed", removal, err, health.Storage.LegacyDatabaseBytes)
	}
	if _, err := os.Lstat(appdata.UsageLegacyDatabasePath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old database still exists: %v", err)
	}
	if health, err := runtime.Service().GetHealth(ctx); err != nil || health.Storage.LegacyDatabaseBytes != 0 {
		t.Fatalf("storage after removal = %#v, %v", health.Storage, err)
	}
}
