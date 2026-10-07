package client

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	backend "cursor/internal/backend"
	serverconfig "cursor/internal/backend/server/config"
)

// TestGetStateReportsUnloadableConfig 钉住:config.yaml 无法加载时,ProxyState 下发降级态、
// 失败原因与副本路径,前端才能显示横幅;原文件保持不动。
func TestGetStateReportsUnloadableConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	broken := "providers: [oops\n"
	if err := os.WriteFile(configPath, []byte(broken), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store := serverconfig.NewStore(configPath, dir)
	host, err := backend.NewHost(store, nil)
	if err != nil {
		t.Fatalf("配置无法加载时 backend host 仍应建出: %v", err)
	}
	service := &ProxyService{configPath: configPath, logsRoot: dir, store: store, backendHost: host}

	state := service.GetState()
	if !state.ConfigDegraded || state.ConfigError == "" || state.ConfigBackupPath == "" {
		t.Fatalf("应下发降级态、原因与副本路径: %+v", state)
	}
	if saved, _ := os.ReadFile(configPath); string(saved) != broken {
		t.Fatalf("原文被改动: %q", string(saved))
	}
}

// TestGetStateReportsArchivedConfigAfterSave 钉住:显式保存覆盖了无法加载的原文后,ProxyState 不再报降级,
// 但下发副本路径,前端据此告诉用户原文去了哪。
func TestGetStateReportsArchivedConfigAfterSave(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(configPath, []byte("providers: [oops\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store := serverconfig.NewStore(configPath, dir)
	host, err := backend.NewHost(store, nil)
	if err != nil {
		t.Fatalf("new backend host: %v", err)
	}
	backup := host.ConfigHealth().BackupPath
	if _, err := host.SaveConfig(context.Background(), serverconfig.DefaultConfig()); err != nil {
		t.Fatalf("save: %v", err)
	}
	state := (&ProxyService{store: store, backendHost: host}).GetState()
	if state.ConfigDegraded || backup == "" || state.ConfigArchivedPath != backup {
		t.Fatalf("保存后应清除降级态并下发副本路径 %q: %+v", backup, state)
	}
}

// TestGetStateOmitsConfigHealthWhenLoadable 钉住:配置正常时健康字段保持零值(omitempty 不下发)。
func TestGetStateOmitsConfigHealthWhenLoadable(t *testing.T) {
	_, _, store := newTestClientStore(t)
	host, err := backend.NewHost(store, nil)
	if err != nil {
		t.Fatalf("new backend host: %v", err)
	}
	state := (&ProxyService{store: store, backendHost: host}).GetState()
	if state.ConfigDegraded || state.ConfigError != "" || state.ConfigBackupPath != "" || state.ConfigArchivedPath != "" {
		t.Fatalf("配置正常时不应带降级字段: %+v", state)
	}
}
