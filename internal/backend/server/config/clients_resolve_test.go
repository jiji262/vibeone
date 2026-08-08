package config

import "testing"

func resolveFixtureConfig(t *testing.T) (Config, string) {
	t.Helper()
	cfg, err := NormalizeConfig(Config{
		Providers: []ProviderConfig{testProviderFixture()},
	})
	if err != nil {
		t.Fatalf("fixture normalize: %v", err)
	}
	providerID := cfg.Providers[0].ID
	cfg.Clients = map[string]ClientBindingConfig{
		ClientClaudeCode: {Enabled: true, PrimaryProviderID: providerID, TierOverrides: map[string]TierTargetConfig{}},
	}
	return cfg, providerID
}

func TestTierFromAlias(t *testing.T) {
	cases := []struct{ model, want string }{
		{"cursorhub-haiku", "haiku"},
		{"cursorhub-opus", "opus"},
		{"CURSORHUB-FABLE", "fable"},
		{"claude-sonnet-4-6", "sonnet"}, // 非别名回退默认档
		{"", "sonnet"},
	}
	for _, item := range cases {
		if got := TierFromAlias(ClientClaudeCode, item.model); got != item.want {
			t.Fatalf("TierFromAlias(%q) = %q, want %q", item.model, got, item.want)
		}
	}
	if got := TierFromAlias(ClientCodex, "anything"); got != "main" {
		t.Fatalf("codex 默认档应为 main,得到 %q", got)
	}
}

func TestMatchTierModelKeywordAndFallback(t *testing.T) {
	provider := ProviderConfig{Models: []ProviderModelConfig{
		{ModelID: "claude-sonnet-4-6", Enabled: true},
		{ModelID: "claude-haiku-4-5", Enabled: true},
	}}
	model, ok := MatchTierModel(provider, "haiku")
	if !ok || model.ModelID != "claude-haiku-4-5" {
		t.Fatalf("haiku 档应关键词命中,得到 %#v ok=%v", model, ok)
	}
	// opus 无关键词命中 → 回退首个启用模型
	model, ok = MatchTierModel(provider, "opus")
	if !ok || model.ModelID != "claude-sonnet-4-6" {
		t.Fatalf("opus 档应回退首个启用模型,得到 %#v ok=%v", model, ok)
	}
}

func TestResolveClientTierTarget(t *testing.T) {
	cfg, providerID := resolveFixtureConfig(t)
	provider, model, err := ResolveClientTierTarget(cfg, ClientClaudeCode, "haiku")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if provider.ID != providerID || model.ModelID != "claude-haiku-4-5" {
		t.Fatalf("解析结果不对: provider=%s model=%s", provider.ID, model.ModelID)
	}
	// 覆写优先于主 Provider 匹配
	cfg.Clients[ClientClaudeCode].TierOverrides["haiku"] = TierTargetConfig{ProviderID: providerID, ModelID: "claude-sonnet-4-6"}
	_, model, err = ResolveClientTierTarget(cfg, ClientClaudeCode, "haiku")
	if err != nil || model.ModelID != "claude-sonnet-4-6" {
		t.Fatalf("覆写应优先: model=%s err=%v", model.ModelID, err)
	}
	// 未启用接管 → 报错
	binding := cfg.Clients[ClientClaudeCode]
	binding.Enabled = false
	cfg.Clients[ClientClaudeCode] = binding
	if _, _, err := ResolveClientTierTarget(cfg, ClientClaudeCode, "sonnet"); err == nil {
		t.Fatal("未启用接管应报错")
	}
}
