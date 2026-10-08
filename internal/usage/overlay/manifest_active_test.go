package overlay

import (
	"os"
	"testing"
)

// ManifestActive 给托管清单用:如实报告导出设置是否仍写在客户端配置里,且只读——
// 不拿锁、不 reconcile,读的前后客户端配置与 manifest 逐字节不变。
func TestManifestActiveTracksEnableDisable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"C":"1"}}`))
	if active, err := manager.ManifestActive(Claude); err != nil || active {
		t.Fatalf("从未启用时应为 false, got active=%t err=%v", active, err)
	}
	mustEnable(t, manager, Claude)
	settings, manifest := readFileBytes(t, paths.ClaudeSettings), readFileBytes(t, paths.ClaudeManifest)
	if active, err := manager.ManifestActive(Claude); err != nil || !active {
		t.Fatalf("启用后应为 true, got active=%t err=%v", active, err)
	}
	assertFileBytes(t, paths.ClaudeSettings, settings)
	assertFileBytes(t, paths.ClaudeManifest, manifest)
	if active, err := manager.ManifestActive(Codex); err != nil || active {
		t.Fatalf("另一个来源不受影响, got active=%t err=%v", active, err)
	}
	if err := manager.Disable(Claude); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if active, err := manager.ManifestActive(Claude); err != nil || active {
		t.Fatalf("停用后应为 false, got active=%t err=%v", active, err)
	}
}

// manifest 读坏时报错(状态未知),不能当成「没有生效」。
func TestManifestActiveReportsUnreadableManifest(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexManifest, []byte("{broken"))
	if _, err := manager.ManifestActive(Codex); err == nil {
		t.Fatal("manifest 读坏时应返回错误")
	}
	assertFileBytes(t, paths.CodexManifest, []byte("{broken"))
}

func readFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}
