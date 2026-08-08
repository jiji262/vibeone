package clients

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func desktopFixture(t *testing.T) (ClaudeDesktopPaths, string) {
	t.Helper()
	dir := t.TempDir()
	paths := ClaudeDesktopPaths{
		NormalConfig: filepath.Join(dir, "Claude", "claude_desktop_config.json"),
		ThreePConfig: filepath.Join(dir, "Claude-3p", "claude_desktop_config.json"),
		ProfileDir:   filepath.Join(dir, "Claude-3p", "configLibrary"),
	}
	if err := os.MkdirAll(filepath.Dir(paths.NormalConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.NormalConfig, []byte(`{"userPref":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return paths, filepath.Join(dir, "backups")
}

func TestApplyClaudeDesktopGateway(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	// 预置其它工具的 meta entry,验证共存不踩踏。
	if err := writeJSONObjectAtomic(paths.metaPath(), map[string]any{
		"appliedId": "other-id",
		"entries":   []any{map[string]any{"id": "other-id", "name": "cc-switch"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	normal := readTestJSON(t, paths.NormalConfig)
	threeP := readTestJSON(t, paths.ThreePConfig)
	if normal["deploymentMode"] != "3p" || threeP["deploymentMode"] != "3p" {
		t.Fatalf("双根配置都应写 3p: %#v %#v", normal, threeP)
	}
	if normal["userPref"] != float64(1) {
		t.Fatal("增量写入不得丢既有字段")
	}
	profile := readTestJSON(t, paths.profilePath())
	if profile["inferenceGatewayBaseUrl"] != "http://127.0.0.1:18081/claude" ||
		profile["inferenceGatewayApiKey"] != "cursorhub-relay" ||
		profile["inferenceGatewayAuthScheme"] != "bearer" ||
		profile["inferenceProvider"] != "gateway" {
		t.Fatalf("profile 网关字段错误: %#v", profile)
	}
	models, _ := profile["inferenceModels"].([]any)
	if len(models) != 4 {
		t.Fatalf("应写四档别名: %#v", models)
	}
	first := models[0].(map[string]any)
	if first["name"] != "cursorhub-haiku" || first["labelOverride"] != "cursorhub-haiku" {
		t.Fatalf("模型应为稳定别名: %#v", first)
	}
	if _, exists := first["supports1m"]; exists {
		t.Fatal("不得写 supports1m 键")
	}
	meta := readTestJSON(t, paths.metaPath())
	if meta["appliedId"] != claudeDesktopProfileID {
		t.Fatalf("appliedId 应指向我们: %#v", meta)
	}
	entries, _ := meta["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("其它工具 entry 必须保留: %#v", entries)
	}
}

func TestApplyClaudeDesktopGatewayIdempotent(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	baseURL, key := "http://127.0.0.1:18081/claude", "cursorhub-relay"
	if err := ApplyClaudeDesktopGateway(paths, backupDir, baseURL, key); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	firstBackups, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	watched := []string{paths.NormalConfig, paths.ThreePConfig, paths.profilePath(), paths.metaPath()}
	beforeContent := map[string][]byte{}
	beforeModTime := map[string]time.Time{}
	for _, path := range watched {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		beforeContent[path] = data
		beforeModTime[path] = info.ModTime()
	}
	// 第二次 apply 已是期望状态:必须短路,零写盘零备份。
	if err := ApplyClaudeDesktopGateway(paths, backupDir, baseURL, key); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	secondBackups, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondBackups) != len(firstBackups) {
		t.Fatalf("幂等调用不得新增备份: %d -> %d", len(firstBackups), len(secondBackups))
	}
	for _, path := range watched {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, beforeContent[path]) || !info.ModTime().Equal(beforeModTime[path]) {
			t.Fatalf("幂等调用不得改写文件 %s(内容或 mtime 变化)", path)
		}
	}
}

func TestRestoreClaudeDesktopOfficial(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err != nil {
		t.Fatal(err)
	}
	// 预置 enterpriseConfig 残留(旧版本行为/手改),恢复时应精确清理。
	threeP := readTestJSON(t, paths.ThreePConfig)
	threeP["enterpriseConfig"] = map[string]any{
		"inferenceGatewayBaseUrl": "http://stale", "keepMe": true,
	}
	if err := writeJSONObjectAtomic(paths.ThreePConfig, threeP); err != nil {
		t.Fatal(err)
	}
	if err := RestoreClaudeDesktopOfficial(paths, backupDir); err != nil {
		t.Fatalf("restore: %v", err)
	}
	normal := readTestJSON(t, paths.NormalConfig)
	restored := readTestJSON(t, paths.ThreePConfig)
	if normal["deploymentMode"] != "1p" || restored["deploymentMode"] != "1p" {
		t.Fatal("恢复应写回 1p")
	}
	enterprise, _ := restored["enterpriseConfig"].(map[string]any)
	if enterprise == nil || enterprise["keepMe"] != true {
		t.Fatalf("enterpriseConfig 用户键必须保留: %#v", restored)
	}
	if _, exists := enterprise["inferenceGatewayBaseUrl"]; exists {
		t.Fatal("网关残留键应被清理")
	}
	if fileExists(paths.profilePath()) {
		t.Fatal("profile 文件应被删除")
	}
	meta := readTestJSON(t, paths.metaPath())
	if _, exists := meta["appliedId"]; exists {
		t.Fatalf("entries 已空时 appliedId 应删除: %#v", meta)
	}
}

func TestRestoreKeepsForeignAppliedID(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err != nil {
		t.Fatal(err)
	}
	// 用户手动切到其它 profile:appliedId 已不指向我们,恢复时绝不覆盖。
	meta := readTestJSON(t, paths.metaPath())
	meta["appliedId"] = "other-id"
	meta["entries"] = append(meta["entries"].([]any), map[string]any{"id": "other-id", "name": "cc-switch"})
	if err := writeJSONObjectAtomic(paths.metaPath(), meta); err != nil {
		t.Fatal(err)
	}
	if err := RestoreClaudeDesktopOfficial(paths, backupDir); err != nil {
		t.Fatalf("restore: %v", err)
	}
	after := readTestJSON(t, paths.metaPath())
	if after["appliedId"] != "other-id" {
		t.Fatalf("指向他人的 appliedId 不得改动: %#v", after)
	}
}

func TestApplyRollsBackOnFailure(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	// 把 configLibrary 位置占成普通文件,迫使 profile 写入的 MkdirAll 失败。
	if err := os.MkdirAll(filepath.Dir(paths.ProfileDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ProfileDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err == nil {
		t.Fatal("profile 写入失败时 apply 应报错")
	}
	normal := readTestJSON(t, paths.NormalConfig)
	if _, exists := normal["deploymentMode"]; exists {
		t.Fatalf("失败后根配置必须回滚: %#v", normal)
	}
}
