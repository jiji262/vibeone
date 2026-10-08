package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// 没有快照条目(接管期间数据目录被删、清单丢了)时,Codex 的接管残留只能按「我方值」剥:
// auth.json 里的占位 key,config.toml 里我方模板写入的根键与 [model_providers.custom](name = "VibeOne")。
// 用户自己的内容逐字节留下;要剥的文件解析不了时一个字节都不写。

const codexUserConfigWithExtras = "approval_policy = \"never\"\nmodel = \"gpt-5\"\n\n[mcp_servers.docs]\ncommand = \"docs-mcp\"\n"

// codexResidueWithoutSnapshot 走真实 Apply 再丢掉条目,造出「有接管残留、没有快照」的现场。
func codexResidueWithoutSnapshot(t *testing.T, auth string, config string) (string, string) {
	t.Helper()
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, auth)
	writeFileT(t, configPath, config)
	applyCodexForTest(t)
	if err := ForgetSnapshot(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	if !liveIsManaged(serverconfig.ClientCodex) || !LiveMayCarryTakeover(serverconfig.ClientCodex) {
		t.Fatal("前提:live 应是接管残留")
	}
	return authPath, configPath
}

func backupCountT(t *testing.T, tag string) int {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(backupsDirPath(), tag+"-*.bak"))
	if err != nil {
		t.Fatal(err)
	}
	return len(matches)
}

func TestRestoreWithoutSnapshotStripsCodexTemplateResidue(t *testing.T) {
	authPath, configPath := codexResidueWithoutSnapshot(t, `{"OPENAI_API_KEY":"sk-user-original"}`, codexUserConfigWithExtras)
	authBackups, configBackups := backupCountT(t, "codex-auth"), backupCountT(t, "codex-config")
	if err := RestoreWithoutSnapshot(serverconfig.ClientCodex, restoreTestRelay); err != nil {
		t.Fatalf("无快照时 Codex 应只剥我方值: %v", err)
	}
	if liveIsManaged(serverconfig.ClientCodex) || LiveMayCarryTakeover(serverconfig.ClientCodex) {
		t.Fatal("剥完后不应再有接管证据")
	}
	config := mustReadT(t, configPath)
	for _, ours := range []string{"VibeOne", "vibeone-", "model_providers", "model_provider", "disable_response_storage"} {
		if strings.Contains(config, ours) {
			t.Fatalf("config.toml 仍有我方值 %q:\n%s", ours, config)
		}
	}
	for _, kept := range []string{"approval_policy = \"never\"", "[mcp_servers.docs]", "command = \"docs-mcp\""} {
		if !strings.Contains(config, kept) {
			t.Fatalf("用户自己的内容 %q 不能被剥掉:\n%s", kept, config)
		}
	}
	if auth := mustReadT(t, authPath); strings.Contains(auth, serverconfig.RelayPlaceholderKey) {
		t.Fatalf("auth.json 仍有占位 key: %s", auth)
	}
	if backupCountT(t, "codex-auth") != authBackups+1 || backupCountT(t, "codex-config") != configBackups+1 {
		t.Fatal("剥值前应先把两个文件各备份一份")
	}
}

// 接管期间重新登录:auth.json 已不含占位 key,是用户的新凭据,逐字节不动;config 照样剥。
func TestRestoreWithoutSnapshotKeepsCodexRelogin(t *testing.T) {
	authPath, configPath := codexResidueWithoutSnapshot(t, `{"OPENAI_API_KEY":"sk-user-original"}`, "")
	relogin := `{"auth_mode":"chatgpt","tokens":{"access_token":"relogin-during-takeover"}}`
	writeFileT(t, authPath, relogin)
	if err := RestoreWithoutSnapshot(serverconfig.ClientCodex, restoreTestRelay); err != nil {
		t.Fatalf("restore without snapshot: %v", err)
	}
	if got := mustReadT(t, authPath); got != relogin {
		t.Fatalf("重新登录的凭据必须逐字节保留: %q", got)
	}
	if config := mustReadT(t, configPath); strings.TrimSpace(config) != "" {
		t.Fatalf("整份都是我方模板时应剥成空 config(Codex 官方默认): %q", config)
	}
	if liveIsManaged(serverconfig.ClientCodex) {
		t.Fatal("剥完后不应再判为接管中")
	}
}

// 要剥的 config.toml 解析不了:两个文件都不写(包括本可单独剥掉的占位 key),错误给出手工出路。
func TestRestoreWithoutSnapshotRefusesUnparseableCodexConfig(t *testing.T) {
	authPath, configPath := codexResidueWithoutSnapshot(t, `{"OPENAI_API_KEY":"sk-user-original"}`, "")
	broken := mustReadT(t, configPath) + "\n[broken\n"
	writeFileT(t, configPath, broken)
	authBefore := mustReadT(t, authPath)
	err := RestoreWithoutSnapshot(serverconfig.ClientCodex, restoreTestRelay)
	if err == nil {
		t.Fatal("config.toml 解析不了时不能「成功」")
	}
	for _, hint := range []string{configPath, "[model_providers.custom]", backupsDirPath()} {
		if !strings.Contains(err.Error(), hint) {
			t.Fatalf("错误应给出手工出路(缺 %q): %v", hint, err)
		}
	}
	if mustReadT(t, configPath) != broken || mustReadT(t, authPath) != authBefore {
		t.Fatal("拒绝时两个文件都必须逐字节不变")
	}
}

// 没有接管证据(用户自己的回环 /codex/v1 与真实 key):no-op,不写文件也不写备份。
func TestRestoreWithoutSnapshotLeavesUserCodexAlone(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	userAuth := `{"OPENAI_API_KEY":"sk-user"}`
	userConfig := "model_provider = \"custom\"\nmodel = \"gpt-user\"\n\n[model_providers.custom]\nname = \"mine\"\nbase_url = \"http://127.0.0.1:8080/codex/v1\"\n"
	writeFileT(t, authPath, userAuth)
	writeFileT(t, configPath, userConfig)
	if err := RestoreWithoutSnapshot(serverconfig.ClientCodex, restoreTestRelay); err != nil {
		t.Fatalf("无证据时应为 no-op: %v", err)
	}
	if mustReadT(t, authPath) != userAuth || mustReadT(t, configPath) != userConfig {
		t.Fatal("无证据时文件必须逐字节不变")
	}
	if entries, _ := os.ReadDir(backupsDirPath()); len(entries) != 0 {
		t.Fatalf("no-op 不应写备份: %d 份", len(entries))
	}
}

// auth.json 有占位 key、config.toml 没有模板证据:只剥 auth。单独一行 model_provider = "custom"
// (没有任何 custom 表)按我方判据也算「我方根键」,没有模板证据时不能凭它剥用户的 config。
func TestRestoreWithoutSnapshotNeedsTemplateEvidenceForCodexConfig(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	userConfig := "model_provider = \"custom\"\nmodel = \"gpt-user\"\n"
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"vibeone-relay"}`)
	writeFileT(t, configPath, userConfig)
	if err := RestoreWithoutSnapshot(serverconfig.ClientCodex, restoreTestRelay); err != nil {
		t.Fatalf("restore without snapshot: %v", err)
	}
	if got := mustReadT(t, configPath); got != userConfig {
		t.Fatalf("没有模板证据时 config.toml 必须逐字节不变: %q", got)
	}
	if strings.Contains(mustReadT(t, authPath), serverconfig.RelayPlaceholderKey) {
		t.Fatal("占位 key 应被剥掉")
	}
}

// config.toml 写失败时,本次剥掉占位 key 的 auth.json 要回滚到调用开始时的字节。
func TestRestoreWithoutSnapshotRollsBackCodexAuthOnConfigFailure(t *testing.T) {
	authPath, configPath := codexResidueWithoutSnapshot(t, `{"OPENAI_API_KEY":"sk-user-original"}`, "")
	authBefore := mustReadT(t, authPath)
	writes := 0
	previousHook := clientPathMutationHook
	clientPathMutationHook = func(stage string) {
		if stage != "parent-opened" {
			return
		}
		writes++
		if writes == 2 { // 第 1 次写 auth.json,第 2 次写 config.toml:让目标变成目录
			if err := os.Remove(configPath); err != nil {
				t.Error(err)
			}
			if err := os.Mkdir(configPath, 0o755); err != nil {
				t.Error(err)
			}
		}
	}
	defer func() { clientPathMutationHook = previousHook }()
	err := RestoreWithoutSnapshot(serverconfig.ClientCodex, restoreTestRelay)
	if err == nil || !strings.Contains(err.Error(), "auth.json 已回滚") {
		t.Fatalf("config 写失败应报错并回滚 auth: %v", err)
	}
	if got := mustReadT(t, authPath); got != authBefore {
		t.Fatalf("auth.json 应回滚到调用开始时的字节: %q", got)
	}
}
