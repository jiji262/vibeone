package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestBackgroundWriteSkipsUnnoticedBrokenFile 钉住:用户刚把 config.yaml 写坏、节流窗口内热重载还没发现时,
// 后台写入(切换 agent 模型记哈希)不覆盖它,而是进入降级态、只改内存;横幅不得声称「本次保存」覆盖了原文。
// 修好文件后热重载照常恢复:降级时记下的失败快照不能挡住修好的文件。
func TestBackgroundWriteSkipsUnnoticedBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, healthTestProviderYAML)
	broken := "providers: [typo\n"
	writeConfigFile(t, path, broken)
	holdReloadThrottle(manager)
	if err := manager.SaveLastAgentModelHash(context.Background(), "hash-1"); err != nil {
		t.Fatalf("save hash: %v", err)
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("后台写入覆盖了用户刚写坏的文件: %q", string(saved))
	}
	health := manager.Health()
	if !health.Degraded || health.ArchivedPath != "" || !hasCorruptCopyOf(t, path, broken) {
		t.Fatalf("应进入降级态、留副本且不给「本次保存」提示: %+v", health)
	}
	if got := manager.currentConfig(); got.LastAgentModelHash != "hash-1" || len(got.Providers) != 1 {
		t.Fatalf("内存应沿用上次有效配置并记下哈希: hash=%q providers=%d", got.LastAgentModelHash, len(got.Providers))
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	forceReload(manager)
	if got := manager.Current(); len(got.Providers) != 1 || manager.Health().Degraded {
		t.Fatalf("修好文件后应清除降级态: %+v", manager.Health())
	}
}

// TestStoreSaveRefusesUnloadableFile 钉住:后台写入用的 Store.Save 遇到无法加载的原文(语法或语义错误)拒写、
// 留副本并返回 *CorruptConfigError,与 Load 同一判据;原文能加载时照常写盘。
func TestStoreSaveRefusesUnloadableFile(t *testing.T) {
	cases := map[string]struct {
		body       string
		unloadable bool
	}{
		"语法错误": {body: "providers: [oops\n", unloadable: true},
		"语义错误": {body: semanticInvalidYAML, unloadable: true},
		"正常":   {body: healthTestProviderYAML, unloadable: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			writeConfigFile(t, path, tc.body)
			_, err := NewStore(path, "").Save(context.Background(), DefaultConfig())
			var corrupt *CorruptConfigError
			if errors.As(err, &corrupt) != tc.unloadable || (!tc.unloadable && err != nil) {
				t.Fatalf("拒写判据与 Load 不一致: err=%v 期望无法加载=%v", err, tc.unloadable)
			}
			saved, _ := os.ReadFile(path)
			if (string(saved) == tc.body) != tc.unloadable {
				t.Fatalf("无法加载的原文应保持不动、能加载的应被覆盖: %q", string(saved))
			}
			if tc.unloadable && (corrupt.BackupPath == "" || !hasCorruptCopyOf(t, path, tc.body)) {
				t.Fatalf("拒写时应留副本: %+v", corrupt)
			}
		})
	}
}
