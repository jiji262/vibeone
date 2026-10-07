package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// assertOwnerOnly 断言文件权限位为 0600。Windows 上 Go 的 mode 位不映射 ACL,跳过。
func assertOwnerOnly(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("%s 权限为 %#o,期望 0600:配置里是渠道 API Key 明文", path, mode)
	}
}

// TestSaveWritesOwnerOnlyConfig 钉住:config.yaml 落盘即 0600。
func TestSaveWritesOwnerOnlyConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.yaml")
	store := NewStore(path, "")

	if _, err := store.Save(context.Background(), DefaultConfig()); err != nil {
		t.Fatalf("save: %v", err)
	}
	assertOwnerOnly(t, path)
}

// TestLoadTightensExistingConfigPermissions 钉住:存量安装(0644 写出的配置及其
// .bak-* 副本)在加载时被就地收紧,不需要用户手动 chmod。
func TestLoadTightensExistingConfigPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 无 chmod 语义")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	backup := path + ".bak-1700000000"
	for _, item := range []string{path, backup} {
		if err := os.WriteFile(item, []byte("backendListenAddr: \"127.0.0.1:8080\"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", item, err)
		}
	}

	if _, err := NewStore(path, "").Load(context.Background()); err != nil {
		t.Fatalf("load: %v", err)
	}
	assertOwnerOnly(t, path)
	assertOwnerOnly(t, backup)
}

// TestLoadQuarantinesCorruptConfig 钉住:加载失败只另存副本,原文件逐字节不变、不写默认值,
// 用户修正原文件后即可直接生效。
func TestLoadQuarantinesCorruptConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "providers: [not-a-mapping\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cfg, err := NewStore(path, "").Load(context.Background())
	var corrupt *CorruptConfigError
	if !errors.As(err, &corrupt) {
		t.Fatalf("期望 CorruptConfigError,实际 %v", err)
	}
	if cfg.BackendListenAddr != DefaultConfig().BackendListenAddr {
		t.Fatalf("加载失败应返回默认配置,实际 %+v", cfg)
	}
	if !strings.HasPrefix(corrupt.BackupPath, path+".corrupt-") {
		t.Fatalf("副本路径不符: %q", corrupt.BackupPath)
	}
	for _, target := range []string{corrupt.BackupPath, path} {
		saved, readErr := os.ReadFile(target)
		if readErr != nil || string(saved) != original {
			t.Fatalf("%s 应与原文逐字节相同: %v / %q", target, readErr, string(saved))
		}
	}
	assertOwnerOnly(t, corrupt.BackupPath)
}

// TestRepeatedCorruptLoadKeepsSingleCopy 钉住:Store.Load 被高频调用,同一内容只能留一份副本。
func TestRepeatedCorruptLoadKeepsSingleCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("providers: [x\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store := NewStore(path, "")
	for range 3 {
		_, _ = store.Load(context.Background())
	}
	copies, _ := filepath.Glob(path + ".corrupt-*")
	if len(copies) != 1 {
		t.Fatalf("同一内容应只有 1 份副本,实际 %d: %v", len(copies), copies)
	}
}

// TestSemanticInvalidConfigIsPreservedToo 钉住:语义校验失败(未知 client)同样不改原文。
func TestSemanticInvalidConfigIsPreservedToo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "clients:\n  not-a-client:\n    enabled: true\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := NewStore(path, "").Load(context.Background())
	var corrupt *CorruptConfigError
	if !errors.As(err, &corrupt) {
		t.Fatalf("期望 CorruptConfigError,实际 %v", err)
	}
	if saved, _ := os.ReadFile(path); string(saved) != original {
		t.Fatalf("原文被改动: %q", string(saved))
	}
}
