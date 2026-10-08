//go:build !windows

package clients

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// TestBackupRetentionIgnoresForeignEntries:备份目录对用户可见,里面可能有符号链接、
// fifo、目录或用户自己的文件。名字再像本仓命名,不是普通文件也一律不动,且接管不因此失败。
func TestBackupRetentionIgnoresForeignEntries(t *testing.T) {
	home := setSecureHome(t)
	for index := range 12 {
		writeBackupFixture(t, fmt.Sprintf("claude-settings-%d.bak", 2000+index))
	}
	dir := backupsDirPath()
	target := filepath.Join(home, "elsewhere.txt")
	writeFileT(t, target, "do not touch")
	foreign := map[string]func(path string) error{
		"claude-settings-1.bak":   func(path string) error { return os.Symlink(target, path) },
		"claude-settings-2.bak":   func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"claude-settings-3.bak":   func(path string) error { return os.Mkdir(path, 0o700) },
		"claude-settings-old.bak": func(path string) error { return os.WriteFile(path, []byte("x"), 0o600) },
		"notes.txt":               func(path string) error { return os.WriteFile(path, []byte("x"), 0o600) },
	}
	for name, create := range foreign {
		if err := create(filepath.Join(dir, name)); err != nil {
			t.Fatalf("造 %s: %v", name, err)
		}
	}
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"}}`)
	if err := Apply(serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{Enabled: true}, restoreTestRelay); err != nil {
		t.Fatalf("备份目录里有异物时接管不应失败: %v", err)
	}
	for name := range foreign {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("非本仓普通文件 %s 被动了: %v", name, err)
		}
	}
	if data, _ := os.ReadFile(target); string(data) != "do not touch" {
		t.Fatal("符号链接指向的文件被动了")
	}
	regular := 0
	for _, name := range backupNamesWithPrefix(t, "claude-settings-") {
		if _, isForeign := foreign[name]; !isForeign {
			regular++
		}
	}
	if regular != clientBackupKeepPerGroup {
		t.Fatalf("本仓普通备份应收敛到 %d 份,实际 %d", clientBackupKeepPerGroup, regular)
	}
}
