package clients

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestCaptureOriginalIsIdempotent(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"},"statusLine":{"type":"command"}}`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("capture: %v", err)
	}
	snapshot := filepath.Join(originalDirPath(), "claude-settings.json")
	first, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatalf("快照未落盘: %v", err)
	}
	// 快照必须逐字节等于原文件(非残留态不做任何重序列化)
	if string(first) != `{"env":{"FOO":"bar"},"statusLine":{"type":"command"}}` {
		t.Fatalf("快照不是逐字节拷贝: %q", first)
	}
	// 改 live 后重复捕获,快照必须保持首次内容
	writeFileT(t, path, `{"env":{"FOO":"changed"}}`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("recapture: %v", err)
	}
	second, _ := os.ReadFile(snapshot)
	if string(first) != string(second) {
		t.Fatal("快照被重复捕获覆盖")
	}
}

func TestCaptureRecordsMissingFiles(t *testing.T) {
	setTempHome(t)
	// codex 两个文件都不存在:existed=false 也是有效捕获状态
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture: %v", err)
	}
	captured, capturedAt, err := SnapshotInfo(serverconfig.ClientCodex)
	if err != nil || !captured || capturedAt <= 0 {
		t.Fatalf("SnapshotInfo = %v %d %v", captured, capturedAt, err)
	}
	if _, err := os.Stat(filepath.Join(originalDirPath(), "codex-auth.json")); !os.IsNotExist(err) {
		t.Fatal("不存在的文件不应产生快照文件")
	}
	if captured, _, _ := SnapshotInfo(serverconfig.ClientClaudeCode); captured {
		t.Fatal("未捕获的客户端不应报已捕获")
	}
}

func TestCaptureSanitizesResidue(t *testing.T) {
	setTempHome(t)
	// 崩溃残留场景:live 里躺着本应用的占位配置,不能把它存成恢复基线
	claudePath, _ := claudeSettingsPath()
	writeFileT(t, claudePath, `{"env":{"ANTHROPIC_AUTH_TOKEN":"vibeone-relay","ANTHROPIC_BASE_URL":"http://127.0.0.1:18081/claude","API_TIMEOUT_MS":"600000"},"hooks":{}}`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("capture: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(originalDirPath(), "claude-settings.json"))
	text := string(data)
	if strings.Contains(text, "vibeone-relay") || strings.Contains(text, "127.0.0.1") {
		t.Fatalf("残留未清洗: %s", text)
	}
	if !strings.Contains(text, "API_TIMEOUT_MS") || !strings.Contains(text, "hooks") {
		t.Fatalf("用户自有配置被误删: %s", text)
	}

	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"vibeone-relay","tokens":{"id_token":"x"}}`)
	writeFileT(t, configPath, "model_provider = \"custom\"\nbase_url = \"http://127.0.0.1:18081/codex/v1\"\n")
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture codex: %v", err)
	}
	authSnap, _ := os.ReadFile(filepath.Join(originalDirPath(), "codex-auth.json"))
	if strings.Contains(string(authSnap), "vibeone-relay") {
		t.Fatal("codex auth 占位 key 未清洗")
	}
	if !strings.Contains(string(authSnap), "id_token") {
		t.Fatal("OAuth 登录材料不应被清掉")
	}
	configSnap, _ := os.ReadFile(filepath.Join(originalDirPath(), "codex-config.toml"))
	if len(configSnap) != 0 {
		t.Fatalf("残留 config 快照应为空(官方默认),得到 %q", configSnap)
	}
}

func TestRestoreRoundTrip(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"FOO":"bar"}}`
	writeFileT(t, path, original)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("capture: %v", err)
	}
	// 接管态 live 由真实 applyClaude 写出;恢复后逐字节回到原文
	if err := applyClaude(restoreTestRelay); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("restore: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != original {
		t.Fatalf("恢复内容不一致: %q", data)
	}
	// 恢复前必须无条件备份当前 live
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil || len(entries) == 0 {
		t.Fatal("恢复前未备份当前 live")
	}
	// 字段级语义:接管期间用户删掉自己的键(FOO),恢复不再把它写回
	if err := applyClaude(restoreTestRelay); err != nil {
		t.Fatalf("apply: %v", err)
	}
	editClaudeLive(t, path, func(_ map[string]any, env map[string]any) { delete(env, "FOO") })
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if text := mustReadT(t, path); strings.Contains(text, "FOO") || strings.Contains(text, "vibeone-relay") {
		t.Fatalf("应保留用户的删除且剥掉占位键: %q", text)
	}
}

func TestRestoreDeletesFilesThatDidNotExist(t *testing.T) {
	setTempHome(t)
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture: %v", err)
	}
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"vibeone-relay"}`)
	writeFileT(t, configPath, "model_provider = \"custom\"\n")
	if err := Restore(serverconfig.ClientCodex); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(authPath); !os.IsNotExist(err) {
		t.Fatal("捕获时不存在的 auth.json 应被删除")
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatal("捕获时不存在的 config.toml 应被删除")
	}
}

func TestRestoreCodexRollsBackAuthOnConfigFailure(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"real-key"}`)
	writeFileT(t, configPath, "wire_api = \"chat\"\n")
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture: %v", err)
	}
	// 模拟接管后的 live,再让 config 恢复必然失败(目标是目录)
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"vibeone-relay"}`)
	if err := os.Remove(configPath); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := os.MkdirAll(configPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := Restore(serverconfig.ClientCodex); err == nil {
		t.Fatal("config 恢复失败应报错")
	}
	// 回滚基准是「本次 Restore 调用开始时」的字节,不是原始快照
	data, _ := os.ReadFile(authPath)
	if string(data) != `{"OPENAI_API_KEY":"vibeone-relay"}` {
		t.Fatalf("auth 应回滚到恢复前字节: %q", data)
	}
}

func TestRestoreWithoutSnapshotFails(t *testing.T) {
	setTempHome(t)
	if err := Restore(serverconfig.ClientClaudeCode); err == nil {
		t.Fatal("无快照应报错")
	}
}

// TestCaptureOriginalConcurrentDifferentClientsNoLostUpdate 复现 finding #6:
// 两个不同 clientID 并发首次 CaptureOriginal 时,manifest.json 的 read-modify-write
// 必须串行化,否则后写入的一方会用不含对方新条目的 manifest 整体覆盖磁盘。
func TestCaptureOriginalConcurrentDifferentClientsNoLostUpdate(t *testing.T) {
	setTempHome(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, clientID := range []string{serverconfig.ClientClaudeCode, serverconfig.ClientCodex} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			errs <- CaptureOriginal(id)
		}(clientID)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("CaptureOriginal: %v", err)
		}
	}
	claudeCaptured, _, err := SnapshotInfo(serverconfig.ClientClaudeCode)
	if err != nil {
		t.Fatalf("SnapshotInfo claude-code: %v", err)
	}
	codexCaptured, _, err := SnapshotInfo(serverconfig.ClientCodex)
	if err != nil {
		t.Fatalf("SnapshotInfo codex: %v", err)
	}
	if !claudeCaptured || !codexCaptured {
		t.Fatalf("并发捕获后两个客户端的 manifest 条目都应保留: claude=%v codex=%v", claudeCaptured, codexCaptured)
	}
}

// TestRollbackFileReturnsErrorOnFailure 复现 finding #2:rollbackFile 曾用 `_ =`
// 吞掉回滚失败,调用方无条件宣称"已回滚"。修复后 rollbackFile 必须如实返回
// 回滚是否成功,不能在真失败时静默返回 nil。
func TestRollbackFileReturnsErrorOnFailure(t *testing.T) {
	home := setTempHome(t)

	t.Run("existed_write_failure", func(t *testing.T) {
		// 目标是目录时 atomicWrite 的 rename 必然失败。
		target := filepath.Join(home, "rollback-dir-target")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := rollbackFile(target, []byte("previous"), true); err == nil {
			t.Fatal("回滚到目录路径应报错,不能静默返回成功")
		}
	})

	t.Run("existed_write_success", func(t *testing.T) {
		target := filepath.Join(home, "rollback-ok.json")
		writeFileT(t, target, `{"stale":true}`)
		if err := rollbackFile(target, []byte(`{"restored":true}`), true); err != nil {
			t.Fatalf("正常回滚不应报错: %v", err)
		}
		data, _ := os.ReadFile(target)
		if string(data) != `{"restored":true}` {
			t.Fatalf("回滚内容不对: %q", data)
		}
	})

	t.Run("not_existed_removes_file", func(t *testing.T) {
		target := filepath.Join(home, "rollback-remove.json")
		writeFileT(t, target, `{"leftover":true}`)
		if err := rollbackFile(target, nil, false); err != nil {
			t.Fatalf("删除应成功: %v", err)
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatal("existed=false 时应删除刚写入的新文件")
		}
	})

	t.Run("not_existed_target_missing_is_not_error", func(t *testing.T) {
		target := filepath.Join(home, "never-existed.json")
		if err := rollbackFile(target, nil, false); err != nil {
			t.Fatalf("目标本就不存在时不应报错: %v", err)
		}
	})
}

func TestManifestCorruptFailureModes(t *testing.T) {
	setTempHome(t)
	writeFileT(t, manifestPath(), `{corrupt`)
	// 写路径保护性拒绝:损坏时既不捕获也不恢复,防止覆盖/误删
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err == nil {
		t.Fatal("manifest 损坏时 CaptureOriginal 应拒绝")
	}
	err := Restore(serverconfig.ClientClaudeCode)
	if err == nil {
		t.Fatal("manifest 损坏时 Restore 应拒绝")
	}
	// 错误信息必须给出用户出路:manifest 路径 + 备份目录路径
	if !strings.Contains(err.Error(), manifestPath()) || !strings.Contains(err.Error(), backupsDirPath()) {
		t.Fatalf("错误信息未给出手工出路: %v", err)
	}
}

// TestImportExistingIgnoresOurPlaceholder 钉住:本应用写入的占位残留不算「用户已有的
// 第三方配置」,否则接管向导会把占位 key 预填成用户渠道密钥。
func TestImportExistingIgnoresOurPlaceholder(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"ANTHROPIC_BASE_URL":"https://relay.example","ANTHROPIC_AUTH_TOKEN":"vibeone-relay"}}`)
	draft, err := ImportExisting(serverconfig.ClientClaudeCode)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if draft.Found {
		t.Fatalf("占位残留不应被当成第三方配置: %+v", draft)
	}
}
