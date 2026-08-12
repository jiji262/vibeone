package clients

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestOverlayRollbackRestoresCodexSidecarButLeavesComposedConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	authPath := filepath.Join(home, ".codex", "auth.json")
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeOverlayRollbackFixture(t, authPath, "auth-before")
	writeOverlayRollbackFixture(t, configPath, "config-before")
	rollback, err := PrepareOverlaySidecarRollback(serverconfig.ClientCodex)
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(authPath, []byte("auth-after")); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(configPath, []byte("config-after")); err != nil {
		t.Fatal(err)
	}
	if err := rollback(); err != nil {
		t.Fatal(err)
	}
	assertOverlayRollbackFixture(t, authPath, "auth-before")
	assertOverlayRollbackFixture(t, configPath, "config-after")
}

func writeOverlayRollbackFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertOverlayRollbackFixture(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("%s = %q, want %q", path, data, want)
	}
}

func TestClaudeOverlayRollbackLeavesComposedConfigToManager(t *testing.T) {
	rollback, err := PrepareOverlaySidecarRollback(serverconfig.ClientClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if err := rollback(); err != nil {
		t.Fatal(err)
	}
}

func TestOverlayRollbackRejectsUnknownClient(t *testing.T) {
	if rollback, err := PrepareOverlaySidecarRollback("unknown"); err == nil || rollback != nil {
		t.Fatalf("unknown rollback present=%t, err=%v", rollback != nil, err)
	}
}
