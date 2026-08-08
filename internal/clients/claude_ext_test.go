package clients

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func readTestJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return payload
}

func TestApplyVSCodePrimaryAPIKey(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	backupDir := filepath.Join(dir, "backups")
	statePath := filepath.Join(dir, "integration_state.json")
	if err := os.WriteFile(configPath, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(configPath, backupDir, statePath, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	payload := readTestJSON(t, configPath)
	if payload["primaryApiKey"] != "any" || payload["theme"] != "dark" {
		t.Fatalf("应增量写入且保留既有字段: %#v", payload)
	}
	if readTestJSON(t, statePath)["vscodeMarkerManaged"] != true {
		t.Fatal("写入标记后必须落接管记录")
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("写前必须落备份: %v %d", err, len(entries))
	}
	if err := ApplyVSCodePrimaryAPIKey(configPath, backupDir, statePath, false); err != nil {
		t.Fatalf("unmanage: %v", err)
	}
	payload = readTestJSON(t, configPath)
	if _, exists := payload["primaryApiKey"]; exists {
		t.Fatalf("关闭应删除标记键: %#v", payload)
	}
	if flag, _ := readTestJSON(t, statePath)["vscodeMarkerManaged"].(bool); flag {
		t.Fatal("删除成功后接管记录应清除")
	}
}

func TestApplyVSCodePrimaryAPIKeyDefensive(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	statePath := filepath.Join(dir, "integration_state.json")
	missing := filepath.Join(dir, "config.json")
	// 键与文件都不存在时 no-op,不凭空建文件。
	if err := ApplyVSCodePrimaryAPIKey(missing, backupDir, statePath, false); err != nil {
		t.Fatalf("no-op 不应报错: %v", err)
	}
	if fileExists(missing) {
		t.Fatal("不应凭空创建文件")
	}
	// 用户自己填的 primaryApiKey 不是我们的标记,关闭时不得删除。
	if err := os.WriteFile(missing, []byte(`{"primaryApiKey":"sk-user-own"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(missing, backupDir, statePath, false); err != nil {
		t.Fatalf("defensive: %v", err)
	}
	if readTestJSON(t, missing)["primaryApiKey"] != "sk-user-own" {
		t.Fatal("用户自己的值不得被删除")
	}
	// 损坏文件必须拒写。
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte(`not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(corrupt, backupDir, statePath, true); err == nil {
		t.Fatal("非法 JSON 应拒绝写入")
	}
	if data, _ := os.ReadFile(corrupt); string(data) != `not-json` {
		t.Fatal("拒写时不得改动原文件")
	}
}

func TestApplyVSCodePrimaryAPIKeyKeepsForeignMarker(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	statePath := filepath.Join(dir, "integration_state.json")
	configPath := filepath.Join(dir, "config.json")
	// 外部配置管理工具写入的同值标记:现值是 "any" 但我方接管记录不存在,
	// managed=false 绝不删除(r2 §2:"any" 不是 CursorHub 专属值)。
	if err := os.WriteFile(configPath, []byte(`{"primaryApiKey":"any"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(configPath, backupDir, statePath, false); err != nil {
		t.Fatalf("unmanage: %v", err)
	}
	if readTestJSON(t, configPath)["primaryApiKey"] != "any" {
		t.Fatal("无接管记录时不得删除他方写入的标记")
	}
	if fileExists(statePath) {
		t.Fatal("no-op 不得凭空创建状态文件")
	}
	if entries, err := os.ReadDir(backupDir); err == nil && len(entries) > 0 {
		t.Fatal("no-op 不得产生备份")
	}
}

func TestApplyOnboardingSkip(t *testing.T) {
	dir := t.TempDir()
	claudeJSON := filepath.Join(dir, ".claude.json")
	backupDir := filepath.Join(dir, "backups")
	if err := os.WriteFile(claudeJSON, []byte(`{"numStartups":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyOnboardingSkip(claudeJSON, backupDir, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	payload := readTestJSON(t, claudeJSON)
	if payload["hasCompletedOnboarding"] != true || payload["numStartups"] != float64(3) {
		t.Fatalf("应写标记且保留既有字段: %#v", payload)
	}
	// 关闭是 no-op:该键可能是 Claude Code 自己写的,删除会误伤。
	if err := ApplyOnboardingSkip(claudeJSON, backupDir, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if readTestJSON(t, claudeJSON)["hasCompletedOnboarding"] != true {
		t.Fatal("关闭开关不得删除引导完成标记")
	}
}

func TestWithRollbackRestoresOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a.json")
	if err := os.WriteFile(target, []byte(`{"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("中途失败")
	err := withRollback([]string{target}, filepath.Join(dir, "backups"), func() error {
		if err := writeJSONObjectAtomic(target, map[string]any{"broken": true}); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("应透传业务错误: %v", err)
	}
	if readTestJSON(t, target)["keep"] != true {
		t.Fatal("失败后必须按快照回滚")
	}
}
