package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

// 接管中异常退出、随后快照条目丢了(例如删过数据目录):Codex 只剩模板残留、没有快照。
// 全部还原不能每次都报「尚未保存原始快照」,还原后下次启动也不能再报残留;用户自己的设置要留下。
func TestRestoreAllClearsCodexResidueWithoutSnapshot(t *testing.T) {
	service, home := residueTestService(t)
	authPath := filepath.Join(home, ".codex", "auth.json")
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeLiveFile(t, authPath, codexOriginalAuth)
	writeLiveFile(t, configPath, "approval_policy = \"never\"\n"+codexOriginalConfig)
	saved := saveEnabledClientConfig(t, service.store, serverconfig.ClientCodex, nil)
	if err := clientsengine.Apply(serverconfig.ClientCodex, saved.Clients[serverconfig.ClientCodex], "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}
	if err := clientsengine.ForgetSnapshot(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	service.CaptureLaunchResidue()
	if got := service.GetLaunchResidue().State; got != launchResidueFound {
		t.Fatalf("前提:启动时应检测到残留, got %q", got)
	}

	footprint, err := runRestoreAll(t, service, RestoreAllOptions{})
	if err != nil {
		t.Fatalf("没有快照的 Codex 残留不应让全部还原失败: %v", err)
	}
	if footprint.Pending {
		t.Fatalf("还原后不应再有待还原项: %+v", footprint)
	}
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(config), "VibeOne") || !strings.Contains(string(config), "approval_policy = \"never\"") {
		t.Fatalf("应只剥我方值、留下用户设置:\n%s", config)
	}

	nextLaunch := &ProxyService{
		configPath:          service.configPath,
		logsRoot:            service.logsRoot,
		store:               service.store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}
	nextLaunch.CaptureLaunchResidue()
	if got := nextLaunch.GetLaunchResidue().State; got != launchResidueClean {
		t.Fatalf("还原后下次启动不应再报残留, got %q", got)
	}
}
