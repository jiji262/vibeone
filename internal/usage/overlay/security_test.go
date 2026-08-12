//go:build !windows

package overlay

import (
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
)

func TestNewManagerRestrictsProductionStateAndRawPathsToUsageRoot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	usageRoot := appdata.UsageDataRootPath()
	claudeState, _ := appdata.UsageOverlayStatePath(string(Claude))
	claudeLock, _ := appdata.UsageOverlayLockPath(string(Claude))
	codexState, _ := appdata.UsageOverlayStatePath(string(Codex))
	codexLock, _ := appdata.UsageOverlayLockPath(string(Codex))
	paths := Paths{
		ClaudeSettings: filepath.Join(t.TempDir(), "settings.json"),
		CodexConfig:    filepath.Join(t.TempDir(), "config.toml"),
		ClaudeManifest: claudeState,
		CodexManifest:  codexState,
		ClaudeLock:     claudeLock,
		CodexLock:      codexLock,
	}
	options := Options{SourceTokens: testSourceTokens(), RawBodyRoot: appdata.UsageClaudeRawBodyRootPath()}
	if _, err := NewManager(paths, options); err != nil {
		t.Fatalf("valid production paths: %v", err)
	}
	options.AtomicWrite = AtomicWrite
	if _, err := NewManager(paths, options); err == nil {
		t.Fatal("production manager accepted injected writer")
	}
	options.AtomicWrite = nil
	options.RawBodyRoot = filepath.Join(t.TempDir(), "raw")
	if _, err := NewManager(paths, options); err == nil {
		t.Fatal("raw body path outside usage root accepted")
	}
	options.RawBodyRoot = appdata.UsageClaudeRawBodyRootPath()
	paths.ClaudeLock = filepath.Join(usageRoot, "inside-but-wrong.lock")
	if _, err := NewManager(paths, options); err == nil {
		t.Fatal("noncanonical production lock path accepted")
	}
}

func TestAtomicWriteRejectsSymlinkTargetAndParent(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	writeTestFile(t, target, []byte("secret"))
	link := filepath.Join(root, "config.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(link, []byte("changed")); err == nil {
		t.Fatal("symlink target accepted")
	}
	assertFileBytes(t, target, []byte("secret"))

	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkedDir := filepath.Join(root, "linked")
	if err := os.Symlink(realDir, linkedDir); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(filepath.Join(linkedDir, "config.json"), []byte("changed")); err == nil {
		t.Fatal("symlink parent accepted")
	}
}

func TestEnableRejectsSymlinkConfigWithoutWrites(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	target := filepath.Join(filepath.Dir(paths.ClaudeSettings), "real.json")
	writeTestFile(t, target, []byte(`{"env":{}}`))
	if err := os.Symlink(target, paths.ClaudeSettings); err != nil {
		t.Fatal(err)
	}
	if err := manager.Enable(Claude); err == nil {
		t.Fatal("symlink config accepted")
	}
	assertFileBytes(t, target, []byte(`{"env":{}}`))
	if _, err := os.Stat(paths.ClaudeManifest); !os.IsNotExist(err) {
		t.Fatalf("manifest written for symlink config: %v", err)
	}
}

func TestAtomicWriteUsesOwnerOnlyPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "state.json")
	if err := AtomicWrite(path, []byte("state")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %o", got)
	}
}

func TestProductionStateUsesPrivateUsageStorage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	claudeState, _ := appdata.UsageOverlayStatePath(string(Claude))
	claudeLock, _ := appdata.UsageOverlayLockPath(string(Claude))
	codexState, _ := appdata.UsageOverlayStatePath(string(Codex))
	codexLock, _ := appdata.UsageOverlayLockPath(string(Codex))
	paths := Paths{
		ClaudeSettings: filepath.Join(home, ".claude", "settings.json"),
		CodexConfig:    filepath.Join(home, ".codex", "config.toml"),
		ClaudeManifest: claudeState,
		CodexManifest:  codexState,
		ClaudeLock:     claudeLock,
		CodexLock:      codexLock,
	}
	manager, err := NewManager(paths, Options{
		SourceTokens: testSourceTokens(), RawBodyRoot: appdata.UsageClaudeRawBodyRootPath(),
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{}}`))
	if err := manager.Enable(Claude); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.ClaudeManifest, paths.ClaudeLock} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("%s mode = %o", path, got)
		}
	}
	rawInfo, err := os.Stat(appdata.UsageClaudeRawBodyRootPath())
	if err != nil {
		t.Fatal(err)
	}
	if got := rawInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("raw root mode=%o", got)
	}
}
