package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// reloadThrottleHoldAhead 是 holdReloadThrottle 把上次热重载时间推到未来的幅度:远大于节流间隔,
// 机器再慢,测试里下一次读配置也落在节流窗口内,不会提前发现坏文件。
const reloadThrottleHoldAhead = time.Hour

// holdReloadThrottle 把上次热重载时间推到未来,模拟「文件刚被写坏、节流窗口内热重载还没发现」。
func holdReloadThrottle(manager *Manager) {
	manager.reloadMu.Lock()
	manager.lastReload = time.Now().Add(reloadThrottleHoldAhead)
	manager.reloadMu.Unlock()
}

func newManagerAt(t *testing.T, path, body string) *Manager {
	t.Helper()
	writeConfigFile(t, path, body)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	return manager
}

// TestSaveOverUnnoticedBrokenFileArchivesIt 钉住:热重载还没发现的坏文件(非降级态)被显式保存覆盖前同样留副本,
// 并经 ArchivedPath 告诉用户原文去了哪。
func TestSaveOverUnnoticedBrokenFileArchivesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, healthTestProviderYAML)
	unseen := "providers: [unseen\n"
	writeConfigFile(t, path, unseen)
	holdReloadThrottle(manager)
	if manager.Health().Degraded {
		t.Fatalf("夹具前提:热重载尚未发现坏文件")
	}
	if _, err := manager.Save(context.Background(), manager.currentConfig()); err != nil {
		t.Fatalf("save: %v", err)
	}
	health := manager.Health()
	if health.Degraded || !strings.HasPrefix(health.ArchivedPath, path+".corrupt-") {
		t.Fatalf("应给出副本路径且不处于降级态: %+v", health)
	}
	if saved, _ := os.ReadFile(health.ArchivedPath); string(saved) != unseen {
		t.Fatalf("副本内容应与被覆盖的原文相同: %q", string(saved))
	}
}

// TestArchivedPathSurvivesUntilRestart 钉住:保存覆盖了无法加载的原文后,降级标记清除,
// ArchivedPath 保留到进程重启;之后的热重载成功、再次保存好文件都不清除它。
func TestArchivedPathSurvivesUntilRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, "providers: [oops\n")
	backup := manager.Health().BackupPath
	if backup == "" {
		t.Fatalf("启动期降级应已有副本")
	}
	if _, err := manager.Save(context.Background(), manager.currentConfig()); err != nil {
		t.Fatalf("save: %v", err)
	}
	if health := manager.Health(); health.Degraded || health.ArchivedPath != backup {
		t.Fatalf("保存后应清除降级态并指向副本 %q: %+v", backup, health)
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	forceReload(manager)
	if got := manager.Current(); len(got.Providers) != 1 {
		t.Fatalf("修好的文件应被热重载加载")
	}
	if _, err := manager.Save(context.Background(), manager.currentConfig()); err != nil {
		t.Fatalf("second save: %v", err)
	}
	if health := manager.Health(); health.ArchivedPath != backup {
		t.Fatalf("ArchivedPath 应保留到进程重启: %+v", health)
	}
}

// TestSaveOverLoadableFileLeavesNoArchive 钉住:每次保存都检查原文,但能加载的文件不留副本、不给提示。
func TestSaveOverLoadableFileLeavesNoArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, healthTestProviderYAML)
	if _, err := manager.Save(context.Background(), manager.currentConfig()); err != nil {
		t.Fatalf("save: %v", err)
	}
	if health := manager.Health(); health != (ConfigHealth{}) {
		t.Fatalf("好文件保存后不应有任何健康提示: %+v", health)
	}
	if copies, _ := filepath.Glob(path + ".corrupt-*"); len(copies) != 0 {
		t.Fatalf("好文件不应留副本: %v", copies)
	}
}

// archiveFailNameLength 让「原名 + .tmp」仍在单个文件名 255 字节上限内,
// 「原名 + .corrupt-<纳秒>」超出上限:只有副本写入失败,正常写盘不受影响。
const archiveFailNameLength = 240

// TestSaveRefusesWhenArchiveFails 钉住:原文无法加载且副本写不出来时,显式保存报错、不覆盖原文;
// 同一路径上原文能加载时照常保存(正常路径不变)。
func TestSaveRefusesWhenArchiveFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), strings.Repeat("c", archiveFailNameLength))
	broken := "providers: [oops\n"
	manager := newManagerAt(t, path, broken)
	if _, err := manager.Save(context.Background(), manager.currentConfig()); err == nil {
		t.Fatalf("副本写入失败时显式保存应报错")
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("副本写入失败时原文被覆盖: %q", string(saved))
	}
	if !manager.Health().Degraded {
		t.Fatalf("保存被拒后应仍处于降级态")
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	forceReload(manager)
	if _, err := manager.Save(context.Background(), manager.Current()); err != nil {
		t.Fatalf("原文能加载时应照常保存: %v", err)
	}
}

// raceProbeInterval 是等待并发写入生效时的轮询间隔。
const raceProbeInterval = time.Millisecond

// waitUntil 轮询 done 直到为真或超过 limit。
func waitUntil(limit time.Duration, done func() bool) {
	deadline := time.Now().Add(limit)
	for !done() && time.Now().Before(deadline) {
		time.Sleep(raceProbeInterval)
	}
}

// TestSaveExcludesDegradedMemoryWrite 钉住:显式保存切换内存配置与降级态只改内存的写入互斥。
// 写入方持锁读到旧配置后,让另一个 goroutine 显式保存修好的配置:保存若在锁外切换内存,
// 写入方随后写回的旧快照会覆盖它,而 snapshot 已等于新文件,内存永远停在旧配置。
func TestSaveExcludesDegradedMemoryWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, "providers: [oops\n")
	repairedPath := filepath.Join(t.TempDir(), "repaired.yaml")
	writeConfigFile(t, repairedPath, healthTestProviderYAML)
	repaired, err := NewStore(repairedPath, "").Load(context.Background())
	if err != nil || len(repaired.Providers) != 1 {
		t.Fatalf("夹具应能加载出 1 个 Provider: err=%v", err)
	}
	saved := make(chan error, 1)
	applied := manager.updateCurrentIfDegraded(func(cfg *Config) {
		go func() {
			_, saveErr := manager.Save(context.Background(), repaired)
			saved <- saveErr
		}()
		// 锁外切换内存的实现在这里就能看到新配置;持锁实现下等不到,超时后继续写回。
		waitUntil(reloadRaceWait, func() bool { return len(manager.currentConfig().Providers) == 1 })
		cfg.LastAgentModelHash = "hash-1"
	})
	if saveErr := <-saved; saveErr != nil {
		t.Fatalf("save: %v", saveErr)
	}
	if !applied {
		t.Fatalf("夹具前提:写入时应处于降级态")
	}
	if got := manager.currentConfig(); len(got.Providers) != 1 {
		t.Fatalf("显式保存的配置被降级态写入方的旧快照覆盖: providers=%d", len(got.Providers))
	}
}
