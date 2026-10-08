package client

import (
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

const (
	codexOriginalAuth   = `{"OPENAI_API_KEY":"old-key"}`
	codexOriginalConfig = "model = \"gpt-5\"\n"
	codexNewLogin       = `{"auth_mode":"chatgpt","tokens":{"access_token":"new-token","account_id":"acct-new"}}`
)

// leaveStaleEntry 造出旧版本留下的陈旧条目:接管后按旧版的做法恢复、却不丢条目
// (main 上停用接管从不删条目)。之后 live 已不含我方任何值,条目却还在。
func leaveStaleEntry(t *testing.T, service *ProxyService, clientID string) {
	t.Helper()
	saved := saveEnabledClientConfig(t, service.store, clientID, nil)
	if err := clientsengine.Apply(clientID, saved.Clients[clientID], "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply %s: %v", clientID, err)
	}
	if _, err := clientsengine.RestoreWithPolicy(clientID, clientsengine.RestoreKeepExternal); err != nil {
		t.Fatalf("restore %s: %v", clientID, err)
	}
	captured, _, err := clientsengine.SnapshotInfo(clientID)
	if err != nil || !captured || !clientsengine.LiveFreeOfTakeover(clientID) {
		t.Fatalf("前提:%s 应留下 live 已不含我方值的陈旧条目, captured=%t err=%v", clientID, captured, err)
	}
}

// staleCodexHome 写好 Codex 原始文件并留下陈旧条目,返回 auth.json 与 config.toml 路径。
func staleCodexHome(t *testing.T, service *ProxyService, home string) (string, string) {
	t.Helper()
	authPath := filepath.Join(home, ".codex", "auth.json")
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeLiveFile(t, authPath, codexOriginalAuth)
	writeLiveFile(t, configPath, codexOriginalConfig)
	leaveStaleEntry(t, service, serverconfig.ClientCodex)
	return authPath, configPath
}

// 陈旧条目不是待还原项:用户之后重新登录 Codex,全部还原拿旧快照整份写回 auth.json,
// 会把新登录换成接管前的旧凭据。旧快照只能挪进归档,live 一个字节都不能动。
func TestRestoreAllKeepsUserLoginOverStaleCodexEntry(t *testing.T) {
	service, home := residueTestService(t)
	authPath, configPath := staleCodexHome(t, service, home)
	writeLiveFile(t, authPath, codexNewLogin)
	configBefore, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	footprint, err := runRestoreAll(t, service, RestoreAllOptions{})
	if err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, authPath, codexNewLogin)
	assertFileContent(t, configPath, string(configBefore))
	assertNoSnapshotEntry(t, serverconfig.ClientCodex)
	archived, _ := filepath.Glob(filepath.Join(appdata.UsageClientBackupsRootPath(), "snapshot-archive-codex-auth.json-*"))
	if len(archived) == 0 {
		t.Fatal("陈旧条目的旧快照应挪进归档,不能直接删")
	}
	if data, _ := os.ReadFile(archived[0]); string(data) != codexOriginalAuth {
		t.Fatalf("归档内容应是接管前的 auth.json, got %q", data)
	}
	if footprint.Pending {
		t.Fatalf("还原后不应再有待还原项: %+v", footprint)
	}
}

// Claude 侧的陈旧条目同样只归档:用户之后改过的 settings.json 逐字节不变。
func TestRestoreAllLeavesClaudeSettingsUnderStaleEntry(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, claudePath, takenOverOriginal)
	leaveStaleEntry(t, service, serverconfig.ClientClaudeCode)
	edited := "{\"env\": {\"FOO\": \"baz\"},   \"model\": \"opus\"}"
	writeLiveFile(t, claudePath, edited)

	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, claudePath, edited)
	assertNoSnapshotEntry(t, serverconfig.ClientClaudeCode)
}
