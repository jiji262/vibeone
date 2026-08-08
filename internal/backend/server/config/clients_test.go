package config

import (
	"strings"
	"testing"
)

func testProviderFixture() ProviderConfig {
	return ProviderConfig{
		DisplayName: "Sora",
		Type:        "anthropic",
		BaseURL:     "https://code.sora.locker",
		APIKey:      "sk-test",
		Models: []ProviderModelConfig{
			{ModelID: "claude-sonnet-4-6", Enabled: true},
			{ModelID: "claude-haiku-4-5", Enabled: true},
		},
	}
}

func TestNormalizeConfigFillsRelayDefaults(t *testing.T) {
	cfg, err := NormalizeConfig(Config{})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if cfg.RelayListenAddr != DefaultRelayListenAddr {
		t.Fatalf("relayListenAddr = %q, want %q", cfg.RelayListenAddr, DefaultRelayListenAddr)
	}
	if cfg.Clients == nil || len(cfg.Clients) != 0 {
		t.Fatalf("clients 应初始化为空 map,得到 %#v", cfg.Clients)
	}
}

func TestNormalizeClientsRejectsUnknownClient(t *testing.T) {
	input := Config{Clients: map[string]ClientBindingConfig{"grok": {}}}
	if _, err := NormalizeConfig(input); err == nil || !strings.Contains(err.Error(), "仅支持") {
		t.Fatalf("未知客户端应报错,得到 %v", err)
	}
}

func TestNormalizeClientsEnabledRequiresMatchingProvider(t *testing.T) {
	provider := testProviderFixture()
	// 场景 1:主 Provider 不存在
	input := Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {Enabled: true, PrimaryProviderID: "no-such-id"},
		},
	}
	if _, err := NormalizeConfig(input); err == nil {
		t.Fatal("悬空主 Provider 应报错")
	}
	// 场景 2:类型不匹配(codex 需要 openai 型)
	normalizedProviders, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("provider fixture: %v", err)
	}
	input = Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientCodex: {Enabled: true, PrimaryProviderID: normalizedProviders[0].ID},
		},
	}
	if _, err := NormalizeConfig(input); err == nil {
		t.Fatal("codex 绑定 anthropic 型 Provider 应报错")
	}
}

func TestNormalizeClientsValidRoundTrip(t *testing.T) {
	provider := testProviderFixture()
	normalizedProviders, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("provider fixture: %v", err)
	}
	providerID := normalizedProviders[0].ID
	input := Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {
				Enabled:           true,
				PrimaryProviderID: providerID,
				TierOverrides: map[string]TierTargetConfig{
					"haiku": {ProviderID: providerID, ModelID: "claude-haiku-4-5"},
				},
			},
		},
	}
	cfg, err := NormalizeConfig(input)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	binding := cfg.Clients[ClientClaudeCode]
	if !binding.Enabled || binding.PrimaryProviderID != providerID {
		t.Fatalf("绑定丢失: %#v", binding)
	}
	if binding.TierOverrides["haiku"].ModelID != "claude-haiku-4-5" {
		t.Fatalf("覆写丢失: %#v", binding.TierOverrides)
	}
	// 禁用绑定允许悬空引用(用户删 Provider 后不阻塞保存)
	input.Clients[ClientClaudeCode] = ClientBindingConfig{Enabled: false, PrimaryProviderID: "gone"}
	if _, err := NormalizeConfig(input); err != nil {
		t.Fatalf("禁用绑定不应校验引用: %v", err)
	}
}

// TestNormalizeClientsRejectsLocalCodexPrimaryProvider 覆盖 C4:手改
// config.yaml 让 claude-code(anthropic 型)绑到 local-codex Provider
// (强制 type=openai)必须在配置归一化阶段就报错,错误文案需指出协议
// 类型不匹配这一真实原因,而不是留到 relay 层才以「空 apiKey」的形式炸掉。
func TestNormalizeClientsRejectsLocalCodexPrimaryProvider(t *testing.T) {
	localCodex := localCodexProviderFixture()
	normalizedProviders, err := NormalizeProviderConfigs([]ProviderConfig{localCodex})
	if err != nil {
		t.Fatalf("provider fixture: %v", err)
	}
	input := Config{
		Providers: []ProviderConfig{localCodex},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {Enabled: true, PrimaryProviderID: normalizedProviders[0].ID},
		},
	}
	_, err = NormalizeConfig(input)
	if err == nil {
		t.Fatal("claude-code 绑定 local-codex(openai 型)Provider 应报错")
	}
	if !strings.Contains(err.Error(), "型 Provider") {
		t.Fatalf("错误文案应指出协议类型不匹配这一真实原因,得到 %v", err)
	}
}

// TestNormalizeClientsRejectsLocalCodexTierOverride 覆盖 C4 的档位覆写路径:
// 覆写指向 local-codex Provider 时同样必须命中类型交叉校验。
func TestNormalizeClientsRejectsLocalCodexTierOverride(t *testing.T) {
	claudeProvider := testProviderFixture()
	localCodex := localCodexProviderFixture()
	normalizedProviders, err := NormalizeProviderConfigs([]ProviderConfig{claudeProvider, localCodex})
	if err != nil {
		t.Fatalf("provider fixture: %v", err)
	}
	input := Config{
		Providers: []ProviderConfig{claudeProvider, localCodex},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {
				Enabled:           true,
				PrimaryProviderID: normalizedProviders[0].ID,
				TierOverrides: map[string]TierTargetConfig{
					"haiku": {ProviderID: normalizedProviders[1].ID, ModelID: "gpt-5.6-luna"},
				},
			},
		},
	}
	_, err = NormalizeConfig(input)
	if err == nil {
		t.Fatal("claude-code 档位覆写指向 local-codex(openai 型)Provider 应报错")
	}
	if !strings.Contains(err.Error(), "型 Provider") {
		t.Fatalf("错误文案应指出协议类型不匹配这一真实原因,得到 %v", err)
	}
}

func TestNormalizeClientsInvalidTierRejected(t *testing.T) {
	provider := testProviderFixture()
	normalizedProviders, _ := NormalizeProviderConfigs([]ProviderConfig{provider})
	input := Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {
				Enabled:           true,
				PrimaryProviderID: normalizedProviders[0].ID,
				TierOverrides:     map[string]TierTargetConfig{"main": {ProviderID: "x", ModelID: "y"}},
			},
		},
	}
	if _, err := NormalizeConfig(input); err == nil {
		t.Fatal("claude-code 不支持 main 档,应报错")
	}
}
