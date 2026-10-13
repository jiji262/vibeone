package client

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
	"cursor/internal/cursor"
)

// residueTestService 构造一个不经 NewProxyService 的最小服务(不起 license 心跳、不建 backend)。
func residueTestService(t *testing.T) (*ProxyService, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", "")
	configPath, dir, store := newTestClientStore(t)
	return &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}, home
}

// takeOverClaude 在隔离 HOME 下造出「Claude Code 已接管、没有正常恢复」的现场(异常退出后的样子)。
func takeOverClaude(t *testing.T, service *ProxyService, home string) string {
	t.Helper()
	claudePath := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, claudePath, `{"env":{"FOO":"bar"}}`)
	saved := saveEnabledClientConfig(t, service.store, serverconfig.ClientClaudeCode, nil)
	if err := clientsengine.Apply(serverconfig.ClientClaudeCode, saved.Clients[serverconfig.ClientClaudeCode], "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}
	return claudePath
}

// writeCursorUserSettings 写隔离 HOME 下 Cursor 的 settings.json(各平台路径与 internal/cursor 一致)。
func writeCursorUserSettings(t *testing.T, home string, content string) string {
	t.Helper()
	path := cursorUserSettingsPath(t, home)
	writeLiveFile(t, path, content)
	return path
}

func cursorUserSettingsPath(t *testing.T, home string) string {
	t.Helper()
	switch goruntime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Cursor", "User", "settings.json")
	case "windows":
		return filepath.Join(home, "AppData", "Roaming", "Cursor", "User", "settings.json")
	default:
		return filepath.Join(home, ".config", "Cursor", "User", "settings.json")
	}
}

// forbidCertificateOps 让证书探针与增删一旦被调用就判失败。给服务配上真证书、平台报「支持」,
// 否则 collectCursorCAStatus 在算指纹或判平台时就提前返回,探针根本走不到,守护形同虚设。
func forbidCertificateOps(t *testing.T, service *ProxyService) {
	t.Helper()
	service.caCertPEM = loadTestCertPEM(t)
	original := trustOps
	t.Cleanup(func() { trustOps = original })
	trustOps.PlatformSupportsCAInstall = func() bool { return true }
	trustOps.ListOurCACerts = func(context.Context, ...string) ([]cursor.InstalledCACert, error) {
		t.Error("不应触发证书探针")
		return nil, nil
	}
	trustOps.InstalledLegacySharedCAs = func(context.Context) []string {
		t.Error("不应触发证书探针")
		return nil
	}
	trustOps.ApplyTrustChanges = func(context.Context, cursor.TrustChangeSet) error {
		t.Error("不应移除或安装证书")
		return nil
	}
}

func clientResidue(footprint ManagedFootprint, clientID string) ClientTakeoverState {
	for _, state := range footprint.Clients {
		if state.ClientID == clientID {
			return state
		}
	}
	return ClientTakeoverState{}
}

// 探测类状态的默认值是「未知」,不是「没有残留」(common-mistakes:探测类状态的默认值)。
func TestLaunchResidueUnknownByDefault(t *testing.T) {
	service, _ := residueTestService(t)
	if state := service.GetLaunchResidue().State; state != "" {
		t.Fatalf("还没检测时 state 应为空串(未知), got %q", state)
	}
}

func TestLaunchResidueCleanWhenNothingManaged(t *testing.T) {
	service, _ := residueTestService(t)
	service.CaptureLaunchResidue()
	residue := service.GetLaunchResidue()
	if residue.State != launchResidueClean || residue.Footprint.Pending {
		t.Fatalf("干净的主目录应为 clean, got %+v", residue)
	}
}

// 只拍一次:自启成功会按开关重新接管(或停服时恢复),之后再拍就分不清哪些是上次留下的。
func TestLaunchResidueKeepsFirstCapture(t *testing.T) {
	service, home := residueTestService(t)
	takeOverClaude(t, service, home)

	service.CaptureLaunchResidue()
	residue := service.GetLaunchResidue()
	claude := clientResidue(residue.Footprint, serverconfig.ClientClaudeCode)
	if residue.State != launchResidueFound || !claude.SnapshotCaptured || !claude.Managed {
		t.Fatalf("接管残留应被检出, got %+v", residue)
	}

	if _, err := service.restoreSnapshotLocked(serverconfig.ClientClaudeCode, clientsengine.RestoreKeepExternal, restoreCauseStop); err != nil {
		t.Fatalf("restore: %v", err)
	}
	service.CaptureLaunchResidue()
	if got := service.GetLaunchResidue().State; got != launchResidueFound {
		t.Fatalf("第二次拍不应覆盖首次结果, got %q", got)
	}
	if service.GetManagedFootprint().Pending {
		t.Fatal("托管清单是实时的,恢复之后不应再有待还原项")
	}
}

// 用户自己的代理(公司代理)不是残留;我方写入的回环代理才是。
func TestLaunchResidueIgnoresUserOwnProxy(t *testing.T) {
	service, home := residueTestService(t)
	writeCursorUserSettings(t, home, `{"http.proxy":"http://proxy.corp.example:8080","http.proxySupport":"on"}`)
	service.CaptureLaunchResidue()
	residue := service.GetLaunchResidue()
	if residue.State != launchResidueClean || residue.Footprint.CursorProxy != footprintOff {
		t.Fatalf("用户自己的代理不应算残留, got %+v", residue)
	}

	other, otherHome := residueTestService(t)
	writeCursorUserSettings(t, otherHome, `{"http.proxy":"`+cursor.ProxyURLFromListenAddr(serverconfig.DefaultProxyListenAddr)+`"}`)
	other.CaptureLaunchResidue()
	residue = other.GetLaunchResidue()
	if residue.State != launchResidueFound || residue.Footprint.CursorProxy != footprintOn {
		t.Fatalf("我方回环代理应算残留, got %+v", residue)
	}
}

func TestLaunchResidueDetectsCursorAuthBackup(t *testing.T) {
	service, _ := residueTestService(t)
	writeLiveFile(t, cursorAuthBackupPath(), `{"values":{}}`)
	service.CaptureLaunchResidue()
	residue := service.GetLaunchResidue()
	if residue.State != launchResidueFound || !residue.Footprint.CursorAuthBackup {
		t.Fatalf("登录缓存备份还在应算残留, got %+v", residue)
	}
}

// 托管清单只读现有状态:不读 config.yaml(读坏文件会另存副本),也不触发证书探针。
func TestManagedFootprintReadsNoConfigAndNoCertProbe(t *testing.T) {
	service, _ := residueTestService(t)
	if err := os.WriteFile(service.configPath, []byte("clients: [broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	forbidCertificateOps(t, service)

	footprint := service.GetManagedFootprint()
	if footprint.CursorCAState != "" {
		t.Fatalf("没有缓存时证书状态应为空(未知), got %q", footprint.CursorCAState)
	}
	if copies, _ := filepath.Glob(service.configPath + ".corrupt-*"); len(copies) != 0 {
		t.Fatalf("托管清单不应读取 config.yaml, 却留下了副本 %v", copies)
	}
	service.caStatusCache = &CursorCAStatus{Supported: true, Trusted: true}
	if got := service.GetManagedFootprint().CursorCAState; got != CursorCAStateOK {
		t.Fatalf("有缓存时应给出缓存的证书状态, got %q", got)
	}
}
