package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
)

type cleanupOverlay struct {
	calls     int
	reapplies int
	err       error
}

func (value *cleanupOverlay) RestoreUsageOverlays(context.Context) error {
	value.calls++
	return value.err
}

func (value *cleanupOverlay) ReapplyUsageOverlays(context.Context) error {
	value.reapplies++
	return value.err
}

func TestUsageUninstallStopsRestoresAndRemovesOnlyRuntimeFiles(t *testing.T) {
	isolateAgentTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	database := appdata.UsageDatabasePath()
	blob := filepath.Join(appdata.UsageBlobsRootPath(), "aa", "fact.gz")
	writeCleanupFixture(t, database)
	writeCleanupFixture(t, blob)
	writeCleanupFixture(t, appdata.UsageIPCTokenPath())
	endpoint, _ := appdata.UsageIPCEndpoint()
	writeCleanupFixture(t, endpoint)

	platform := &fakePlatformInstaller{present: true}
	restorer := new(cleanupOverlay)
	cleaner := cleanupForTest(t, platform, restorer)
	if err := cleaner.Uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	if platform.removed != 1 {
		t.Fatalf("uninstall calls = %d", platform.removed)
	}
	if restorer.calls != 1 {
		t.Fatalf("overlay restore calls = %d", restorer.calls)
	}
	for _, path := range []string{database, blob} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("fact path removed %q: %v", path, err)
		}
	}
	for _, path := range []string{appdata.UsageIPCTokenPath(), endpoint} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("runtime path remains %q: %v", path, err)
		}
	}
}

func TestUsageUninstallKeepsRuntimeEvidenceWhenOverlayRestoreFails(t *testing.T) {
	isolateAgentTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	writeCleanupFixture(t, appdata.UsageIPCTokenPath())
	platform := &fakePlatformInstaller{present: true}
	restorer := &cleanupOverlay{err: errors.New("drift")}
	cleaner := cleanupForTest(t, platform, restorer)
	if err := cleaner.Uninstall(context.Background()); err == nil {
		t.Fatal("overlay restore failure hidden")
	}
	if _, err := os.Stat(appdata.UsageIPCTokenPath()); err != nil {
		t.Fatalf("token removed after partial restore: %v", err)
	}
	if len(platform.installed) != 1 {
		t.Fatalf("registration rollback calls = %d", len(platform.installed))
	}
	if restorer.reapplies != 1 {
		t.Fatalf("overlay rollback calls = %d", restorer.reapplies)
	}
}

func TestCleanupOrphanRemovesStaleRegistrationForMissingExecutable(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &fakePlatformInstaller{present: true}
	cleaner := cleanupForTest(t, platform, new(cleanupOverlay))
	cleaner.registeredExecutable = func() (string, error) {
		return filepath.Join(t.TempDir(), "missing-cursorhub"), nil
	}
	removed, err := cleaner.CleanupOrphan(context.Background())
	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if platform.removed != 1 {
		t.Fatalf("orphan uninstall calls = %d", platform.removed)
	}
}

func TestCleanupOrphanLeavesLiveRegistrationAlone(t *testing.T) {
	isolateAgentTestHome(t)
	executable := filepath.Join(t.TempDir(), "cursorhub")
	writeCleanupFixture(t, executable)
	platform := &fakePlatformInstaller{present: true}
	cleaner := cleanupForTest(t, platform, new(cleanupOverlay))
	cleaner.registeredExecutable = func() (string, error) { return executable, nil }
	removed, err := cleaner.CleanupOrphan(context.Background())
	if err != nil || removed || platform.removed != 0 {
		t.Fatalf("removed=%v calls=%d err=%v", removed, platform.removed, err)
	}
}

func TestUsageUpdateRollbackReinstallsAndReappliesOverlay(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &fakePlatformInstaller{present: true}
	restorer := new(cleanupOverlay)
	cleaner := cleanupForTest(t, platform, restorer)
	if enabled, err := cleaner.PrepareUpdate(context.Background()); err != nil || !enabled {
		t.Fatal(err)
	}
	if err := cleaner.RollbackUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(platform.installed) != 1 || restorer.reapplies != 1 {
		t.Fatalf("installs=%d reapplies=%d", len(platform.installed), restorer.reapplies)
	}
}

func TestCleanupSetEnabledUsesLocalInstallAndReappliesOverlay(t *testing.T) {
	isolateAgentTestHome(t)
	platform := new(fakePlatformInstaller)
	restorer := new(cleanupOverlay)
	cleaner := cleanupForTest(t, platform, restorer)
	if err := cleaner.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(platform.installed) != 1 || restorer.reapplies != 1 {
		t.Fatalf("installs=%d reapplies=%d", len(platform.installed), restorer.reapplies)
	}
	if err := cleaner.SetEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if platform.removed != 1 || restorer.calls != 1 {
		t.Fatalf("uninstalls=%d restores=%d", platform.removed, restorer.calls)
	}
}

func TestOrphanMonitorPeriodicallyRemovesMissingPortableRegistration(t *testing.T) {
	home := isolateAgentTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatformInstaller{present: true}
	cleaner := cleanupForTest(t, platform, new(cleanupOverlay))
	cleaner.registeredExecutable = func() (string, error) {
		return filepath.Join(home, "missing-portable"), nil
	}
	monitor := &OrphanMonitor{Cleanup: cleaner, Interval: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := monitor.Start(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-monitor.done:
	case <-time.After(time.Second):
		t.Fatal("periodic orphan cleanup did not finish")
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), time.Second)
	defer shutdownCancel()
	if err := monitor.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	if platform.removed != 1 {
		t.Fatalf("periodic orphan cleanup calls = %d", platform.removed)
	}
}

func TestOrphanMonitorExposesCleanupErrors(t *testing.T) {
	isolateAgentTestHome(t)
	platform := &fakePlatformInstaller{present: true, err: errors.New("query failed")}
	monitor := &OrphanMonitor{Cleanup: cleanupForTest(t, platform, new(cleanupOverlay)), Interval: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	if err := monitor.Start(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for monitor.LastError() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), time.Second)
	defer shutdownCancel()
	if err := monitor.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	if monitor.LastError() == nil {
		t.Fatal("periodic orphan cleanup error is not visible")
	}
}

func cleanupForTest(t *testing.T, platform platformInstaller, restorer OverlayRestorer) *Cleanup {
	t.Helper()
	guardCleanupTestHome(t)
	paths, err := DefaultIPCPaths()
	if err != nil {
		t.Fatal(err)
	}
	return &Cleanup{
		installer:            &Installer{platform: platform, prepare: func() error { return nil }, executable: func() (string, error) { return "/tmp/cursorhub", nil }},
		intent:               NewIntentStore(),
		overlay:              restorer,
		paths:                paths,
		registeredExecutable: func() (string, error) { return "/tmp/cursorhub", nil },
		stat:                 os.Stat,
	}
}

func guardCleanupTestHome(t *testing.T) {
	t.Helper()
	home := os.Getenv("CURSORHUB_USAGE_TEST_HOME")
	root := appdata.UsageDataRootPath()
	if !cleanupTestHomeIsolated(home, root) {
		t.Fatalf("cleanup fixture requires an isolated usage home: home=%q root=%q", home, root)
	}
}

func cleanupTestHomeIsolated(home, root string) bool {
	return home != "" && (root == home || strings.HasPrefix(root, home+string(filepath.Separator)))
}

func TestCleanupFixtureGuardRejectsProductionOrMissingHome(t *testing.T) {
	if cleanupTestHomeIsolated("", appdata.UsageDataRootPath()) {
		t.Fatal("missing test home passed cleanup guard")
	}
	if cleanupTestHomeIsolated(filepath.Join(t.TempDir(), "fixture"), appdata.UsageDataRootPath()) {
		t.Fatal("unrelated test home passed cleanup guard")
	}
}

func writeCleanupFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
}
