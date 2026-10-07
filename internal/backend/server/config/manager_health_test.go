package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// healthTestProviderYAML 是能通过 NormalizeConfig、且含 1 个 Provider 的最小配置(已在 HEAD 上实测可加载)。
const healthTestProviderYAML = `providers:
  - displayName: Probe
    type: openai
    baseURL: https://api.example.com/v1
    apiKey: sk-probe
    models:
      - modelID: gpt-probe
        displayName: gpt-probe
        enabled: true
`

func writeConfigFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	// 热重载按 (size, mtime) 判断变化,显式推进 mtime 避免同一时间粒度内写两次被视为未变。
	future := time.Now().Add(time.Duration(len(body)) * time.Second)
	_ = os.Chtimes(path, future, future)
}

func forceReload(manager *Manager) {
	manager.reloadMu.Lock()
	manager.lastReload = time.Time{}
	manager.reloadMu.Unlock()
}

// TestHotReloadFailureKeepsLastGoodConfig 钉住:运行中把 config.yaml 写坏,跨两个热重载周期
// Provider 不变、磁盘原文不变、进入降级态;修正后恢复并清除降级态。
func TestHotReloadFailureKeepsLastGoodConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, healthTestProviderYAML)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	before := manager.Current()
	if len(before.Providers) != 1 {
		t.Fatalf("夹具应含 1 个 Provider,实际 %d", len(before.Providers))
	}
	broken := "providers: [oops\n"
	writeConfigFile(t, path, broken)
	for range 2 {
		forceReload(manager)
		if got := manager.Current(); len(got.Providers) != 1 {
			t.Fatalf("热重载失败后 Provider 被清空")
		}
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("磁盘原文被改动: %q", string(saved))
	}
	if health := manager.Health(); !health.Degraded || health.BackupPath == "" {
		t.Fatalf("应进入降级态并给出副本路径: %+v", health)
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	forceReload(manager)
	_ = manager.Current()
	if manager.Health().Degraded {
		t.Fatalf("修正后应清除降级态")
	}
}

// TestHotReloadFailureSkipsLastAgentModelHashWrite 钉住:降级态下后台写入只改内存,不覆盖用户正在改的文件。
func TestHotReloadFailureSkipsLastAgentModelHashWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, healthTestProviderYAML)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	broken := "providers: [oops\n"
	writeConfigFile(t, path, broken)
	forceReload(manager)
	_ = manager.Current()
	if err := manager.SaveLastAgentModelHash(context.Background(), "hash-1"); err != nil {
		t.Fatalf("save hash: %v", err)
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("降级态下后台写入覆盖了用户文件: %q", string(saved))
	}
	if manager.LastAgentModelHash() != "hash-1" {
		t.Fatalf("内存中的 LastAgentModelHash 应已更新")
	}
}

// TestStartupWithUnloadableConfigRunsDegraded 钉住:启动期无法加载时 NewManager 不失败,
// 以默认配置运行并标记降级态,原文件不变。
func TestStartupWithUnloadableConfigRunsDegraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	broken := "providers: [oops\n"
	writeConfigFile(t, path, broken)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("启动期无法加载不应让 NewManager 失败: %v", err)
	}
	if !manager.Health().Degraded {
		t.Fatalf("应标记降级态")
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("原文被改动: %q", string(saved))
	}
}
