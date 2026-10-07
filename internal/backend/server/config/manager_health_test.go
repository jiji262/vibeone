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

// TestExplicitSaveWhileDegradedArchivesThenClears 钉住:降级态下显式保存照常写盘,
// 写盘前给磁盘上无法加载的原文留副本(含热重载节流窗口内还没被发现的新坏内容),写盘后清除降级态。
func TestExplicitSaveWhileDegradedArchivesThenClears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, healthTestProviderYAML)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	writeConfigFile(t, path, "providers: [oops\n")
	forceReload(manager)
	_ = manager.Current()
	if !manager.Health().Degraded {
		t.Fatalf("写坏后应进入降级态")
	}
	// 节流窗口内用户又改成另一份坏内容,热重载还没发现它;显式保存不能让它没有副本就被覆盖。
	unseen := "providers: [still-broken\n"
	writeConfigFile(t, path, unseen)
	manager.reloadMu.Lock()
	manager.lastReload = time.Now()
	manager.reloadMu.Unlock()
	if _, err := manager.Save(context.Background(), manager.currentConfig()); err != nil {
		t.Fatalf("降级态下显式保存应照常写盘: %v", err)
	}
	if !hasCorruptCopyOf(t, path, unseen) {
		t.Fatalf("节流窗口内的坏内容没有副本就被覆盖了")
	}
	if health := manager.Health(); health.Degraded {
		t.Fatalf("显式保存成功后应清除降级态: %+v", health)
	}
	reloaded, err := NewStore(path, "").Load(context.Background())
	if err != nil || len(reloaded.Providers) != 1 {
		t.Fatalf("保存后的文件应能重新加载且保留 Provider: err=%v providers=%d", err, len(reloaded.Providers))
	}
}

// hasCorruptCopyOf 判断 .corrupt-* 副本里是否有一份与 want 逐字节相同。
func hasCorruptCopyOf(t *testing.T, path, want string) bool {
	t.Helper()
	copies, err := filepath.Glob(path + ".corrupt-*")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	for _, candidate := range copies {
		if saved, readErr := os.ReadFile(candidate); readErr == nil && string(saved) == want {
			return true
		}
	}
	return false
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

// TestStartupDegradedTracksNewBrokenContentThenRecovers 钉住:启动期降级后,用户改成另一份坏内容时
// 副本路径跟着换成新副本;再修好文件,热重载清除降级态并加载 Provider。
func TestStartupDegradedTracksNewBrokenContentThenRecovers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, "providers: [oops\n")
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	first := manager.Health().BackupPath
	second := "providers: [still-broken\n"
	writeConfigFile(t, path, second)
	forceReload(manager)
	_ = manager.Current()
	health := manager.Health()
	if !health.Degraded || health.BackupPath == first || !hasCorruptCopyOf(t, path, second) {
		t.Fatalf("换成另一份坏内容后应指向新副本(旧 %q): %+v", first, health)
	}
	if saved, _ := os.ReadFile(health.BackupPath); string(saved) != second {
		t.Fatalf("新副本内容不符: %q", string(saved))
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	forceReload(manager)
	if got := manager.Current(); len(got.Providers) != 1 {
		t.Fatalf("修好后应加载 Provider,实际 %d", len(got.Providers))
	}
	if manager.Health().Degraded {
		t.Fatalf("修好后应清除降级态")
	}
}

// reloadRaceWait 是写入回调里等待并发热重载的上限:持锁实现下重载必然等不到,超时后继续写入。
const reloadRaceWait = 200 * time.Millisecond

// TestDegradedMemoryWriteExcludesHotReload 钉住:降级态下只改内存的写入与热重载互斥。
// 写入进行中让另一个 goroutine 热重载已修好的文件:判断与写入若不在同一把锁下,
// 修好的配置会被写入方手里的旧快照覆盖,Provider 再次消失。
func TestDegradedMemoryWriteExcludesHotReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, "providers: [oops\n")
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	reloaded := make(chan struct{})
	applied := manager.updateCurrentIfDegraded(func(cfg *Config) {
		go func() {
			defer close(reloaded)
			forceReload(manager)
			_ = manager.Current()
		}()
		select {
		case <-reloaded:
		case <-time.After(reloadRaceWait):
		}
		cfg.LastAgentModelHash = "hash-1"
	})
	<-reloaded
	if !applied {
		t.Fatalf("降级态下应只改内存")
	}
	if got := manager.currentConfig(); len(got.Providers) != 1 {
		t.Fatalf("热重载加载的配置被旧快照覆盖: providers=%d", len(got.Providers))
	}
}

// TestHealthRecoversWithoutOtherReads 钉住:降级态下修好文件后,只调用 Health(不调用 Current)
// 也能清除降级态,横幅不依赖心跳里别的读配置调用。
func TestHealthRecoversWithoutOtherReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, "providers: [oops\n")
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	forceReload(manager)
	if health := manager.Health(); health.Degraded {
		t.Fatalf("修好文件后 Health 应清除降级态: %+v", health)
	}
	if got := manager.currentConfig(); len(got.Providers) != 1 {
		t.Fatalf("Health 触发的热重载应加载修好的配置,实际 Provider %d", len(got.Providers))
	}
}

// TestHealthWhileHealthyDoesNotReload 钉住正常路径:非降级态下 Health 只读状态,不触发热重载。
func TestHealthWhileHealthyDoesNotReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, healthTestProviderYAML)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	forceReload(manager)
	_ = manager.Health()
	manager.reloadMu.Lock()
	reloaded := !manager.lastReload.IsZero()
	manager.reloadMu.Unlock()
	if reloaded {
		t.Fatalf("非降级态下 Health 不应触发热重载")
	}
}
