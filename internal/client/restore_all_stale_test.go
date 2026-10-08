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

// 陈旧条目之后用户改过的 config.toml:换了模型、加了自己的设置(live 仍不含我方任何值)。
const codexUserEditedConfig = "model = \"gpt-5.5\"\napproval_policy = \"never\"\n"

// staleEntryActions 是除全部还原外会拿快照条目恢复的入口:停服、退出、停用接管(含选「恢复接管前的值」)。
func staleEntryActions(clientID string) []struct {
	name string
	act  func(*ProxyService) error
} {
	return []struct {
		name string
		act  func(*ProxyService) error
	}{
		{"stop", func(service *ProxyService) error { _, err := service.StopProxy(); return err }},
		{"quit", func(service *ProxyService) error { service.ShutdownForQuit(); return nil }},
		{"disable", func(service *ProxyService) error {
			_, err := service.RestoreClientTakeover(clientID)
			return err
		}},
		{"disable-snapshot-policy", func(service *ProxyService) error {
			_, err := service.RestoreClientTakeoverWithPolicy(clientID, "snapshot")
			return err
		}},
	}
}

// 这些入口与全部还原同一结论:陈旧条目只归档,live 一个字节不动。
// 现场:旧版启用过 Codex 接管、停用后条目没删,开关仍开着;升级后本次会话服务没起来(自启被授权闸门
// 拦下、端口被占),期间用户重新 codex login、改过 config.toml。拿旧快照恢复会把新登录换成接管前的旧凭据。
func TestStaleCodexEntryNeverOverwritesUserFiles(t *testing.T) {
	for _, run := range staleEntryActions(serverconfig.ClientCodex) {
		t.Run(run.name, func(t *testing.T) {
			service, home := residueTestService(t)
			authPath, configPath := staleCodexHome(t, service, home)
			writeLiveFile(t, authPath, codexNewLogin)
			writeLiveFile(t, configPath, codexUserEditedConfig)

			if err := run.act(service); err != nil {
				t.Fatalf("%s: %v", run.name, err)
			}
			assertFileContent(t, authPath, codexNewLogin)
			assertFileContent(t, configPath, codexUserEditedConfig)
			assertNoSnapshotEntry(t, serverconfig.ClientCodex)
			archived, _ := filepath.Glob(filepath.Join(appdata.UsageClientBackupsRootPath(), "snapshot-archive-codex-auth.json-*"))
			if len(archived) == 0 {
				t.Fatal("陈旧条目的旧快照应挪进归档,不能直接删")
			}
		})
	}
}

// Claude 侧同理:用户之后删掉了自己的 ANTHROPIC_API_KEY(改用登录),按陈旧条目恢复会把旧 key 补回去。
func TestStaleClaudeEntryLeavesSettingsAlone(t *testing.T) {
	for _, run := range staleEntryActions(serverconfig.ClientClaudeCode) {
		t.Run(run.name, func(t *testing.T) {
			service, home := residueTestService(t)
			claudePath := filepath.Join(home, ".claude", "settings.json")
			writeLiveFile(t, claudePath, `{"env":{"ANTHROPIC_API_KEY":"old-user-key","FOO":"bar"}}`)
			leaveStaleEntry(t, service, serverconfig.ClientClaudeCode)
			edited := `{"env":{"FOO":"baz"}}`
			writeLiveFile(t, claudePath, edited)

			if err := run.act(service); err != nil {
				t.Fatalf("%s: %v", run.name, err)
			}
			assertFileContent(t, claudePath, edited)
			assertNoSnapshotEntry(t, serverconfig.ClientClaudeCode)
		})
	}
}

// 陈旧条目不会被拿来恢复,停用前的预演就不能列出「会保留的外部修改」——否则三选一里的
// 「恢复接管前的值」是一个什么也不做的选项。
func TestPreviewClientRestoreEmptyForStaleCodexEntry(t *testing.T) {
	service, home := residueTestService(t)
	_, configPath := staleCodexHome(t, service, home)
	writeLiveFile(t, configPath, codexUserEditedConfig)

	kept, err := service.PreviewClientRestore(serverconfig.ClientCodex)
	if err != nil || len(kept) != 0 {
		t.Fatalf("陈旧条目的预演应为空, got %q err=%v", kept, err)
	}
}
