package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

// TestStopProxyDegradesWhenSnapshotManifestCorrupt 验证 manifest 损坏时的降级行为:
// 拒绝对该客户端做任何恢复写入(防止覆盖/误删),错误经由返回值与 LastError 透出,
// 停机流程本身仍需完整跑完,不能卡死。
func TestStopProxyDegradesWhenSnapshotManifestCorrupt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	claudePath := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, claudePath, `{"env":{"FOO":"bar"}}`)

	configPath, dir, store := newTestClientStore(t)
	saved := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	binding := saved.Clients[serverconfig.ClientClaudeCode]
	if err := clientsengine.Apply(serverconfig.ClientClaudeCode, binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}
	takenOver, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("读取接管后的 live 文件失败: %v", err)
	}

	manifestPath := filepath.Join(appdata.UsageClientOriginalRootPath(), "manifest.json")
	writeLiveFile(t, manifestPath, `{corrupt`)

	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}

	state, err := service.StopProxy()
	if err == nil {
		t.Fatal("manifest 损坏时应返回错误")
	}
	if !strings.Contains(err.Error(), "快照清单") || !strings.Contains(err.Error(), "已损坏") {
		t.Fatalf("错误信息应指出快照清单损坏: %v", err)
	}
	if state.LastError == "" {
		t.Fatal("manifest 损坏应留下 LastError")
	}
	// 保护性拒绝:manifest 损坏时不应做任何恢复写入,live 文件必须原样不变。
	current, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("读取 live 文件失败: %v", err)
	}
	if string(current) != string(takenOver) {
		t.Fatalf("manifest 损坏时不应改动 live 文件,期望 %q 得到 %q", takenOver, current)
	}
}
