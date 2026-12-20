package appdata

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEnsureAssistantHomeCreatesLayoutOnFreshInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := ensureAssistantLayout(); err != nil {
		t.Fatalf("ensureAssistantLayout 失败: %v", err)
	}
	for _, dir := range []string{RootDir(), DataRootPath(), HistoryRootPath(), RulesRootPath(), LogsRootPath()} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("全新安装缺少目录 %s: %v", dir, err)
		}
	}
}

func TestEnsureAssistantHomeCreatesUsageLayout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := ensureAssistantLayout(); err != nil {
		t.Fatalf("ensureAssistantLayout 失败: %v", err)
	}

	for _, dir := range []string{
		UsageDataRootPath(),
		UsageBlobsRootPath(),
		UsageTempRootPath(),
		UsageCaptureSpoolRootPath(),
		UsageFanoutSpoolRootPath(),
		UsageClaudeRawBodyRootPath(),
		UsageExportsRootPath(),
	} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("usage 目录缺失 %s: %v", dir, err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Errorf("usage 目录权限 %s = %o, want 0700", dir, info.Mode().Perm())
		}
	}

	if got, want := UsageDatabasePath(), filepath.Join(UsageDataRootPath(), "ledger.db"); got != want {
		t.Errorf("usage database path = %q, want %q", got, want)
	}
	// 旧版本写的就是这个文件名,改了就找不到用户的历史。
	if got, want := UsageLegacyDatabasePath(), filepath.Join(UsageDataRootPath(), "usage.db"); got != want {
		t.Errorf("legacy usage database path = %q, want %q", got, want)
	}
	endpoint, err := UsageIPCEndpoint()
	if err != nil {
		t.Fatalf("usage IPC endpoint: %v", err)
	}
	for _, path := range []string{
		UsageIPCTokenPath(),
		endpoint,
		UsageEventCursorPath(),
		UsageOverlayPath(),
		UsageWindowsTaskXMLPath(),
	} {
		if path != endpoint && filepath.Dir(path) != UsageDataRootPath() {
			t.Errorf("usage file path must stay under usage root: %s", path)
		}
	}
}

func TestUsageFileModeIsOwnerOnlyOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses current-user ACLs rather than Unix mode bits")
	}
	if got := UsageFileMode().Perm(); got != 0o600 {
		t.Errorf("usage file mode = %o, want 0600", got)
	}
}

func TestUsageUnixPathsAndSymlinkProtection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket and symlink semantics")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := UsageIPCEndpoint()
	if err != nil {
		t.Fatalf("usage IPC endpoint: %v", err)
	}
	if want := filepath.Join(UsageDataRootPath(), "agent.sock"); got != want {
		t.Errorf("IPC endpoint = %q, want %q", got, want)
	}
	if got, want := UsageOverlayPath(), filepath.Join(UsageDataRootPath(), "otel-overlay.json"); got != want {
		t.Errorf("overlay path = %q, want %q", got, want)
	}
	target := filepath.Join(home, "target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(DataRootPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, UsageDataRootPath()); err != nil {
		t.Fatal(err)
	}
	if err := ensureAssistantLayout(); err == nil {
		t.Fatal("usage root symlink must be rejected")
	}
}

func TestEnsureAssistantHomeRejectsUsageChildSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink semantics")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(UsageDataRootPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "target"), UsageBlobsRootPath()); err != nil {
		t.Fatal(err)
	}
	if err := ensureAssistantLayout(); err == nil {
		t.Fatal("usage child symlink must be rejected")
	}
}

func TestEnsureUsageFilePermissionsAreOwnerOnlyOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses current-user ACLs")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := ensureAssistantLayout(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(UsageDataRootPath(), "private.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureUsageFilePermissions(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("usage file mode = %o, want 0600", got)
	}
}
