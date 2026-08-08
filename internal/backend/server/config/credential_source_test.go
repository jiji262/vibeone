package config

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// localCodexProviderFixture 是本机 Codex 账号渠道的最小合法配置:
// apiKey 恒空(凭据运行时注入,永不落盘),type 复用 openai。
func localCodexProviderFixture() ProviderConfig {
	return ProviderConfig{
		DisplayName:      "本机 Codex 账号",
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		APIKey:           "",
		CredentialSource: CredentialSourceLocalCodex,
		Models: []ProviderModelConfig{
			{ModelID: "gpt-5.6-luna", Enabled: true, OpenAIEndpoint: "/v1/responses"},
			{ModelID: "gpt-5.5", Enabled: true, OpenAIEndpoint: "/v1/responses"},
		},
	}
}

func TestLocalCodexProviderSurvivesNormalizeChain(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{localCodexProviderFixture()}})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	provider := cfg.Providers[0]
	if provider.CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("credentialSource 丢失: %#v", provider)
	}
	if provider.APIKey != "" {
		t.Fatalf("本机账号渠道 apiKey 应恒空,得到 %q", provider.APIKey)
	}
	for _, model := range provider.Models {
		if model.OpenAIEndpoint != "/v1/responses" {
			t.Fatalf("模型 %s 端点应强制 /v1/responses,得到 %q", model.ModelID, model.OpenAIEndpoint)
		}
	}
	if len(cfg.ModelAdapters) != 2 {
		t.Fatalf("投影 adapter 数 = %d", len(cfg.ModelAdapters))
	}
	for _, adapter := range cfg.ModelAdapters {
		if adapter.CredentialSource != CredentialSourceLocalCodex || adapter.APIKey != "" {
			t.Fatalf("投影未携带 credentialSource 或泄漏 apiKey: %#v", adapter)
		}
	}
	// 二次归一化(保存→再读的等价路径)不得丢字段、不得漂移 Provider ID
	again, err := NormalizeConfig(cfg)
	if err != nil {
		t.Fatalf("二次 normalize: %v", err)
	}
	if again.Providers[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatal("二次归一化后 credentialSource 丢失")
	}
	if again.Providers[0].ID != provider.ID {
		t.Fatalf("Provider ID 漂移: %s → %s", provider.ID, again.Providers[0].ID)
	}
}

func TestLocalCodexProviderSurvivesYAMLRoundTrip(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{localCodexProviderFixture()}})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var loaded Config
	if err := yaml.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if loaded.Providers[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("yaml 往返丢失 credentialSource: %s", string(data))
	}
	if strings.Contains(string(data), "credentialSource: \"\"") {
		t.Fatal("普通 Provider 的空 credentialSource 不应落盘(omitempty)")
	}
}

func TestNormalizeProvidersRejectsBadCredentialSource(t *testing.T) {
	unknown := localCodexProviderFixture()
	unknown.CredentialSource = "keychain"
	if _, err := NormalizeProviderConfigs([]ProviderConfig{unknown}); err == nil ||
		!strings.Contains(err.Error(), "credentialSource") {
		t.Fatalf("未知 credentialSource 应显式报错,得到 %v", err)
	}
	wrongType := localCodexProviderFixture()
	wrongType.Type = "anthropic"
	wrongType.Models = []ProviderModelConfig{{ModelID: "m", Enabled: true}}
	if _, err := NormalizeProviderConfigs([]ProviderConfig{wrongType}); err == nil {
		t.Fatal("anthropic 型不允许 local-codex")
	}
	regular := testProviderFixture()
	regular.APIKey = ""
	if _, err := NormalizeProviderConfigs([]ProviderConfig{regular}); err == nil ||
		!strings.Contains(err.Error(), "apiKey") {
		t.Fatalf("普通 Provider 仍必须校验 apiKey 非空,得到 %v", err)
	}
}

// TestNormalizeProvidersRejectsMultipleLocalCodex 覆盖 C3:本机只有一份
// ~/.codex/auth.json,credentialSource=local-codex 的 Provider 至多一个,
// 手改 config.yaml 或未来批量导入路径造出第二个必须显式报错。
func TestNormalizeProvidersRejectsMultipleLocalCodex(t *testing.T) {
	first := localCodexProviderFixture()
	second := localCodexProviderFixture()
	second.DisplayName = "本机 Codex 账号(第二份)"
	if _, err := NormalizeProviderConfigs([]ProviderConfig{first, second}); err == nil ||
		!strings.Contains(err.Error(), "本机 Codex 账号渠道最多只能配置一个") {
		t.Fatalf("第二个 local-codex Provider 应显式报错,得到 %v", err)
	}
}

func TestNormalizeProvidersAllowsSingleLocalCodexAlongsideRegular(t *testing.T) {
	localCodex := localCodexProviderFixture()
	regular := testProviderFixture()
	normalized, err := NormalizeProviderConfigs([]ProviderConfig{localCodex, regular})
	if err != nil {
		t.Fatalf("单个 local-codex + 普通 Provider 应通过校验: %v", err)
	}
	if len(normalized) != 2 {
		t.Fatalf("期望保留 2 个 Provider,得到 %d", len(normalized))
	}
}

func TestLocalCodexProviderForcesEmptyAPIKey(t *testing.T) {
	provider := localCodexProviderFixture()
	provider.APIKey = "sk-user-mistake"
	normalized, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if normalized[0].APIKey != "" {
		t.Fatalf("误填的静态 key 必须被清空,得到 %q", normalized[0].APIKey)
	}
}

func TestResolveModelAdapterChannelCarriesCredentialSource(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{localCodexProviderFixture()}})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	adapters, err := NormalizeModelAdapterConfigs(cfg.ModelAdapters)
	if err != nil {
		t.Fatalf("adapters: %v", err)
	}
	resolved, err := resolveModelAdapterChannel(adapters, "gpt-5.6-luna")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("ResolvedChannel 未携带 credentialSource: %#v", resolved)
	}
	if resolved.APIKey != "" {
		t.Fatalf("ResolvedChannel apiKey 应为空,得到 %q", resolved.APIKey)
	}
}

// TestProvidersFromModelAdaptersPreservesCredentialSource 复现 finding #5:
// 仅剩 modelAdapters 一节(providers 节缺失/清空)时的兼容重建路径必须保留
// credentialSource,否则本机 Codex 账号渠道被兼容路径重建成 apiKey 恒空、
// credentialSource 恒空的 Provider,NormalizeConfig 会因 apiKey 为空而整体报错。
func TestProvidersFromModelAdaptersPreservesCredentialSource(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{localCodexProviderFixture()}})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}

	rebuilt := ProvidersFromModelAdapters(cfg.ModelAdapters)
	if len(rebuilt) != 1 {
		t.Fatalf("重建 Provider 数 = %d, want 1: %#v", len(rebuilt), rebuilt)
	}
	if rebuilt[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("兼容重建路径丢失 credentialSource: %#v", rebuilt[0])
	}

	// 模拟 config.yaml 只剩 modelAdapters 节(providers 节缺失)的真实加载路径:
	// 此前会因 CredentialSource 丢失,在 EffectiveModelAdapters→NormalizeProviderConfigs
	// 报「apiKey 不能为空」这种与真实根因完全不符的错误。
	reloaded, err := NormalizeConfig(Config{ModelAdapters: cfg.ModelAdapters})
	if err != nil {
		t.Fatalf("仅 modelAdapters 节的配置应能正常加载,得到: %v", err)
	}
	if len(reloaded.Providers) != 1 || reloaded.Providers[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("重建后的 Provider 应保留 credentialSource: %#v", reloaded.Providers)
	}
}

func TestLegacyRuntimeSnapshotsCarryCredentialSource(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "config.yaml"), dir)
	manager, err := NewManager(context.Background(), store)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	cfg := manager.Current()
	cfg.Providers = []ProviderConfig{localCodexProviderFixture()}
	if _, err := manager.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	managerSnapshot, err := manager.LegacyRuntimeSnapshot(context.Background())
	if err != nil {
		t.Fatalf("manager snapshot: %v", err)
	}
	if managerSnapshot.ModelAdapters[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatal("manager 拷贝丢失 credentialSource")
	}
	storeSnapshot, err := store.LegacyRuntimeSnapshot(context.Background())
	if err != nil {
		t.Fatalf("store snapshot: %v", err)
	}
	if storeSnapshot.ModelAdapters[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatal("store 拷贝丢失 credentialSource")
	}
}
