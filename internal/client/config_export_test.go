package client

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// usePromptSavePath 把系统保存框换成假实现,测试结束恢复。
func usePromptSavePath(t *testing.T, prompt func(saveDialogRequest) (string, error)) {
	t.Helper()
	previous := promptSavePath
	promptSavePath = prompt
	t.Cleanup(func() { promptSavePath = previous })
}

// exportSecrets 是夹具里出现的全部凭据片段,导出文件里一个都不能有。
var exportSecrets = []string{"sk-secret", "pass-secret", "query-secret", "tok-secret", "header-secret", "frag-secret"}

// newExportTestService 落一份带各种凭据写法的配置:URL 里的账号密码、查询参数,自定义请求头,本机 Codex 渠道。
func newExportTestService(t *testing.T) (*ProxyService, string) {
	t.Helper()
	configPath, dir, store := newTestClientStore(t)
	cfg := serverconfig.DefaultConfig()
	cfg.LastAgentModelHash = "hash-1"
	cfg.Providers = []serverconfig.ProviderConfig{
		{
			DisplayName:          "Alpha",
			Type:                 "openai",
			BaseURL:              "https://user:pass-secret@api.example.com/v1?key=query-secret#frag-secret",
			ModelsURL:            "https://api.example.com/v1/models?token=query-secret",
			APIKey:               "sk-secret-alpha",
			CustomHeadersEnabled: true,
			CustomHeadersJSON:    `{"X-Token":"tok-secret","X-Org":"header-secret"}`,
			Models:               []serverconfig.ProviderModelConfig{{ModelID: "gpt-alpha", DisplayName: "Alpha", Enabled: true}},
		},
		{
			DisplayName:       "Beta",
			Type:              "anthropic",
			BaseURL:           "https://api.example.com",
			APIKey:            "sk-secret-beta",
			CustomHeadersJSON: "Bearer tok-secret-unparsed",
			Models:            []serverconfig.ProviderModelConfig{{ModelID: "claude-beta", Enabled: true}},
		},
		{
			DisplayName:      "Local",
			Type:             "openai",
			BaseURL:          "https://chatgpt.com/backend-api/codex",
			CredentialSource: serverconfig.CredentialSourceLocalCodex,
			Models:           []serverconfig.ProviderModelConfig{{ModelID: "gpt-local", Enabled: true}},
		},
	}
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	return &ProxyService{configPath: configPath, logsRoot: dir, store: store}, configPath
}

func exportOrFail(t *testing.T, service *ProxyService) string {
	t.Helper()
	path, err := service.ExportConfig()
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	return path
}

// TestExportConfigStripsCredentials 钉住:导出包只含渠道与模型,不含 API Key、请求头取值、URL 里的账号密码与查询参数,
// 也不含监听地址、客户端绑定等本机设置;渠道 ID 保留。
func TestExportConfigStripsCredentials(t *testing.T) {
	service, _ := newExportTestService(t)
	target := filepath.Join(t.TempDir(), "export.json")
	var request saveDialogRequest
	usePromptSavePath(t, func(got saveDialogRequest) (string, error) {
		request = got
		return target, nil
	})
	if got := exportOrFail(t, service); got != target {
		t.Fatalf("应返回写入的路径: %q", got)
	}
	if !strings.HasPrefix(request.Filename, "vibeone-config-") || !strings.HasSuffix(request.Filename, ".json") {
		t.Fatalf("保存框的默认文件名不符: %q", request.Filename)
	}
	raw := readFileOrFail(t, target)
	for _, secret := range exportSecrets {
		if strings.Contains(raw, secret) {
			t.Fatalf("导出文件里出现了凭据 %q:\n%s", secret, raw)
		}
	}
	assertExportShape(t, raw, service)
	assertOwnerOnlyFile(t, target)
}

// assertExportShape 核对导出包的顶层字段与每个渠道剥离凭据后的样子。
func assertExportShape(t *testing.T, raw string, service *ProxyService) {
	t.Helper()
	var bundle struct {
		Kind          string                        `json:"kind"`
		SchemaVersion int                           `json:"schemaVersion"`
		Providers     []serverconfig.ProviderConfig `json:"providers"`
	}
	var topLevel map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &topLevel); err != nil || json.Unmarshal([]byte(raw), &bundle) != nil {
		t.Fatalf("导出文件不是合法 JSON: %v", err)
	}
	keys := make([]string, 0, len(topLevel))
	for key := range topLevel {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"kind", "providers", "schemaVersion"}) || bundle.Kind != "vibeone-config" || bundle.SchemaVersion != 1 {
		t.Fatalf("顶层只应有 kind/schemaVersion/providers: %v %q %d", keys, bundle.Kind, bundle.SchemaVersion)
	}
	current, _ := service.LoadUserConfig()
	if len(bundle.Providers) != len(current.Providers) {
		t.Fatalf("渠道数不符: %d", len(bundle.Providers))
	}
	alpha, beta, local := bundle.Providers[0], bundle.Providers[1], bundle.Providers[2]
	if alpha.ID != current.Providers[0].ID || alpha.APIKey != "" || alpha.BaseURL != "https://api.example.com/v1" ||
		alpha.ModelsURL != "https://api.example.com/v1/models" || alpha.CustomHeadersJSON != `{"X-Org":"","X-Token":""}` {
		t.Fatalf("Alpha 剥离后不符: %+v", alpha)
	}
	if len(alpha.Models) != 1 || alpha.Models[0].ModelID != "gpt-alpha" {
		t.Fatalf("模型应原样保留: %+v", alpha.Models)
	}
	if beta.APIKey != "" || beta.CustomHeadersJSON != "" {
		t.Fatalf("解析不了的请求头应整段清空: %+v", beta)
	}
	if local.CredentialSource != serverconfig.CredentialSourceLocalCodex {
		t.Fatalf("凭据来源应保留: %+v", local)
	}
}

func assertOwnerOnlyFile(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("%s 权限为 %#o,期望 0600", path, mode)
	}
}

// TestExportConfigOverwritesExistingFileAsOwnerOnly 钉住:覆盖用户选中的已有文件时同样收紧成 0600。
func TestExportConfigOverwritesExistingFileAsOwnerOnly(t *testing.T) {
	service, _ := newExportTestService(t)
	target := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(target, []byte(strings.Repeat("old content ", 100)), 0o644); err != nil {
		t.Fatalf("seed target: %v", err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	usePromptSavePath(t, func(saveDialogRequest) (string, error) { return target, nil })
	exportOrFail(t, service)
	if raw := readFileOrFail(t, target); strings.Contains(raw, "old content") {
		t.Fatalf("旧内容应被整份替换")
	}
	assertOwnerOnlyFile(t, target)
}

// TestExportConfigCancelledWritesNothing 钉住:用户在保存框里取消时返回空路径,不写任何文件。
func TestExportConfigCancelledWritesNothing(t *testing.T) {
	service, configPath := newExportTestService(t)
	before := readFileOrFail(t, configPath)
	namesBefore := dirEntryNames(t, filepath.Dir(configPath))
	usePromptSavePath(t, func(saveDialogRequest) (string, error) { return "", nil })
	if got := exportOrFail(t, service); got != "" {
		t.Fatalf("取消时应返回空路径: %q", got)
	}
	if readFileOrFail(t, configPath) != before || !slices.Equal(dirEntryNames(t, filepath.Dir(configPath)), namesBefore) {
		t.Fatalf("取消导出不应写任何文件")
	}
}

// TestExportConfigReportsDialogError 钉住:保存框打不开时把原因报给界面。
func TestExportConfigReportsDialogError(t *testing.T) {
	service, _ := newExportTestService(t)
	usePromptSavePath(t, func(saveDialogRequest) (string, error) { return "", errors.New("dialog broken") })
	if _, err := service.ExportConfig(); err == nil || !strings.Contains(err.Error(), "dialog broken") {
		t.Fatalf("应报出保存框错误: %v", err)
	}
}

// TestExportConfigLeavesConfigUntouched 是旧行为钉子:导出不改 config.yaml,也不在配置目录里留任何文件。
func TestExportConfigLeavesConfigUntouched(t *testing.T) {
	service, configPath := newExportTestService(t)
	before := readFileOrFail(t, configPath)
	namesBefore := dirEntryNames(t, filepath.Dir(configPath))
	usePromptSavePath(t, func(saveDialogRequest) (string, error) { return filepath.Join(t.TempDir(), "out.json"), nil })
	exportOrFail(t, service)
	if readFileOrFail(t, configPath) != before || !slices.Equal(dirEntryNames(t, filepath.Dir(configPath)), namesBefore) {
		t.Fatalf("导出不应改动配置目录")
	}
}

// TestDefaultPromptSavePathWithoutAppFails 钉住:没有 Wails 应用(测试进程)时默认实现直接报错,不会去弹系统保存框。
func TestDefaultPromptSavePathWithoutAppFails(t *testing.T) {
	if path, err := defaultPromptSavePath(saveDialogRequest{Filename: "x.json"}); err == nil || path != "" {
		t.Fatalf("没有应用时应报错: %q %v", path, err)
	}
}
