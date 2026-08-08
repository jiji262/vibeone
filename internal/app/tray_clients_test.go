package app

import (
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestCompatibleProvidersFiltersByClientType(t *testing.T) {
	providers := []serverconfig.ProviderConfig{
		{ID: "a", Type: "anthropic", DisplayName: "A"},
		{ID: "o", Type: "openai", DisplayName: "O"},
		{ID: "o2", Type: "openai", DisplayName: "O2"},
	}
	claude := compatibleProviders(providers, serverconfig.ClientClaudeCode)
	if len(claude) != 1 || claude[0].ID != "a" {
		t.Fatalf("claude-code 应只见 anthropic 型,得到 %#v", claude)
	}
	codex := compatibleProviders(providers, serverconfig.ClientCodex)
	if len(codex) != 2 || codex[0].ID != "o" || codex[1].ID != "o2" {
		t.Fatalf("codex 应只见 openai 型且保序,得到 %#v", codex)
	}
	if got := compatibleProviders(providers, "grok"); len(got) != 0 {
		t.Fatalf("未知客户端应无兼容 Provider,得到 %#v", got)
	}
}

func TestTrayNoProviderLabelCoversLocales(t *testing.T) {
	seen := map[string]bool{}
	for _, locale := range []string{"zh-CN", "en-US", "ja-JP", "ru-RU", ""} {
		label := trayNoProviderLabel(locale)
		if label == "" {
			t.Fatalf("locale %q 缺文案", locale)
		}
		seen[label] = true
	}
	// zh-CN 与空 locale 走同一兜底,其余三语各不相同 → 至少 4 种文案
	if len(seen) < 4 {
		t.Fatalf("四语言文案应互不相同,得到 %v", seen)
	}
}
