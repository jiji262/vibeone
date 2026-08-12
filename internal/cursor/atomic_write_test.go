package cursor

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestWriteSettingsFileAtomicConcurrent 覆盖注入与清理两条写路径并发执行的场景。
// 旧实现把临时文件硬编码成 settings.json.tmp，两个写入方共用同一个路径，
// 先完成的一方 rename 走临时文件后，后完成的一方必然拿到 ENOENT。
func TestWriteSettingsFileAtomicConcurrent(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	payloads := [][]byte{
		[]byte("{\n  \"http.proxy\": \"http://127.0.0.1:18080\"\n}\n"),
		[]byte("{\n  \"window.autoDetectColorScheme\": true\n}\n"),
	}

	const writersPerPayload = 16
	var wait sync.WaitGroup
	errs := make([]error, len(payloads)*writersPerPayload)
	for index := range errs {
		wait.Add(1)
		go func(slot int) {
			defer wait.Done()
			errs[slot] = writeSettingsFileAtomic(settingsPath, payloads[slot%len(payloads)])
		}(index)
	}
	wait.Wait()

	for slot, err := range errs {
		if err != nil {
			t.Fatalf("并发写入第 %d 个 writer 失败: %v", slot, err)
		}
	}

	final, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("读取最终配置失败: %v", err)
	}
	if string(final) != string(payloads[0]) && string(final) != string(payloads[1]) {
		t.Fatalf("最终配置既不是任何一个完整写入结果，可能发生了撕裂写: %q", final)
	}

	assertNoLeftoverTempFiles(t, settingsPath)
}

// TestWriteSettingsFileAtomicPreservesMode 锁定 0644 权限，
// os.CreateTemp 默认建的是 0600，漏掉 chmod 会让 Cursor 侧读取权限收紧。
func TestWriteSettingsFileAtomicPreservesMode(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	if err := writeSettingsFileAtomic(settingsPath, []byte("{}\n")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	info, err := os.Stat(settingsPath)
	if err != nil {
		t.Fatalf("读取文件属性失败: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("权限应为 0644，实际 %v", info.Mode().Perm())
	}
}

// TestWriteSettingsFileAtomicMissingDirCleansUp 保证 rename 失败时不留临时文件。
func TestWriteSettingsFileAtomicMissingDirCleansUp(t *testing.T) {
	root := t.TempDir()
	settingsPath := filepath.Join(root, "settings.json")
	if err := writeSettingsFileAtomic(settingsPath, []byte("{}\n")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	// 把目标路径换成目录，rename 必定失败，用来验证清理分支。
	blockedPath := filepath.Join(root, "blocked")
	if err := os.Mkdir(blockedPath, 0o755); err != nil {
		t.Fatalf("准备目录失败: %v", err)
	}
	if err := writeSettingsFileAtomic(blockedPath, []byte("{}\n")); err == nil {
		t.Fatal("rename 到已存在目录应当失败")
	}
	assertNoLeftoverTempFiles(t, settingsPath)
}

func assertNoLeftoverTempFiles(t *testing.T, settingsPath string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(settingsPath))
	if err != nil {
		t.Fatalf("读取目录失败: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("残留临时文件: %s", entry.Name())
		}
	}
}
