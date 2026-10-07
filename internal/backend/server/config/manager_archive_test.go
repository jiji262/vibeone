package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// holdReloadThrottle 把上次热重载时间设为现在,模拟「文件刚被写坏、节流窗口内热重载还没发现」。
func holdReloadThrottle(manager *Manager) {
	manager.reloadMu.Lock()
	manager.lastReload = time.Now()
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
