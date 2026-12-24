package client

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/certs"
)

// 用真实构造器、配置、三个临时监听端口，系统集成只操作隔离的测试目录。
func TestStartProxyIndependentOfLegacyState(t *testing.T) {
	for _, tc := range []struct{ name, previous string }{
		{"fresh", ""},
		{"damaged", "invalid-json"},
		{"expired", `{"licenseKey":"old-test-key","expiresAt":1}`},
		{"revoked", `{"state":"revoked"}`},
		{"permanent", `{"state":"active","expiresAt":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, path := isolatedDesktopService(t, tc.previous)
			state, err := service.StartProxy()
			if err != nil || !state.BackendRunning || !state.RelayRunning || !state.ProxyRunning {
				t.Fatalf("本地服务未完整启动: %+v, %v", state, err)
			}
			if _, err := service.StopProxy(); err != nil {
				t.Fatal(err)
			}
			if tc.previous != "" {
				assertFileContent(t, path, tc.previous)
			} else if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("首次运行不应创建旧文件: %v", err)
			}
		})
	}
}

func isolatedDesktopService(t *testing.T, previous string) (*ProxyService, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", "")
	swapTrustBackend(t, (&recordingBackend{}).backend())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(appdata.DataRootPath(), "license.json")
	if previous != "" {
		writeLiveFile(t, path, previous)
	}
	cfg := serverconfig.DefaultConfig()
	cfg.BackendListenAddr = freeListenAddr(t)
	cfg.RelayListenAddr = freeListenAddr(t)
	cfg.ProxyListenAddr = freeListenAddr(t)
	store := serverconfig.NewStore(appdata.ConfigFilePath(), appdata.LogsRootPath())
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	manager, pem, err := certs.NewGeneratedManager()
	if err != nil {
		t.Fatal(err)
	}
	service := NewProxyService(nil, manager, pem)
	t.Cleanup(service.ShutdownForQuit)
	return service, path
}
