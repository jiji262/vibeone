package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestNormalizeModelIDStripsOneKnownRoutePrefix(t *testing.T) {
	cases := map[string]string{
		"chatgpt/gpt-5.6-sol":        "gpt-5.6-sol",
		" openai/gpt-5.6-sol ":       "gpt-5.6-sol",
		"anthropic/claude-opus-4-8":  "claude-opus-4-8",
		"openai/chatgpt/gpt-5.6-sol": "chatgpt/gpt-5.6-sol",
		"ChatGPT/gpt-5.6-sol":        "ChatGPT/gpt-5.6-sol",
		"azure/gpt-5.6-sol":          "azure/gpt-5.6-sol",
		"gpt-5.6-sol":                "gpt-5.6-sol",
		"":                           "",
	}
	for input, want := range cases {
		if got := pricing.NormalizeModelID(input); got != want {
			t.Fatalf("NormalizeModelID(%q) = %q, want %q", input, got, want)
		}
	}
}

// Codex 有时把模型记成 chatgpt/gpt-5.6-sol(真机 43 次 model_unpriced);库里原名不变,只有查找键去前缀。
func TestLookupNormalizesRoutePrefixes(t *testing.T) {
	catalog := loadCatalog(t)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "chatgpt/gpt-5.6-sol", At: catalogDate,
		Usage: known(1_000, 0, 0, 0, 0, 0, 0),
	})
	if !result.Coverage || result.CanonicalModel != "gpt-5.6-sol" {
		t.Fatalf("prefixed model was not priced: %#v", result)
	}
}

func TestResolveModelMatchesAliasWithRoutePrefix(t *testing.T) {
	catalog := loadCatalog(t)
	resolve := func(aliases map[string]string) string {
		entry, found := pricing.ResolveModel(catalog, pricing.ResolveInput{
			Provider: "openai", BillingSurface: "api", Model: "chatgpt/my-sol", At: catalogDate, Aliases: aliases,
		})
		if !found {
			t.Fatalf("alias for prefixed model not resolved with %v", aliases)
		}
		return entry.CanonicalModel
	}
	if got := resolve(map[string]string{"my-sol": "gpt-5.6-sol"}); got != "gpt-5.6-sol" {
		t.Fatalf("normalized alias key resolved to %q", got)
	}
	// 用户照库里看到的带前缀原名配的别名优先。
	exact := map[string]string{"chatgpt/my-sol": "gpt-5.6-terra", "my-sol": "gpt-5.6-sol"}
	if got := resolve(exact); got != "gpt-5.6-terra" {
		t.Fatalf("exact alias key resolved to %q", got)
	}
}

func TestUnknownQueueDropsPrefixedOfficialModels(t *testing.T) {
	view, err := pricing.BuildPricingSettingsView(loadCatalog(t), pricing.SettingsProjectionInput{
		At: catalogDate, UnknownModels: []pricing.UnknownModel{
			{Provider: "openai", BillingSurface: "api", Model: "chatgpt/gpt-5.6-sol", Count: 43},
		},
	})
	if err != nil || len(view.UnknownQueue) != 0 {
		t.Fatalf("prefixed official model stayed unknown: %#v, %v", view.UnknownQueue, err)
	}
}

// KnowsModel 只看 provider 与模型名(含别名、归一化),不看时间与计费路由:
// 社区价兜底要的是「精选表收没收过这个模型」,而不是「此刻有没有价」。
func TestKnowsModelIgnoresTimeButNotProvider(t *testing.T) {
	catalog := loadCatalog(t)
	checks := []struct {
		provider, model string
		want            bool
	}{
		{"openai", "gpt-5.6-sol", true},
		{"openai", "chatgpt/gpt-5.6-sol", true},
		{"openai", "gpt-5.6-sol-2026-08-05", true},
		{"anthropic", "gpt-5.6-sol", false},
		{"openai", "gpt-5.3-codex-spark", false},
	}
	for _, check := range checks {
		if got := catalog.KnowsModel(check.provider, check.model); got != check.want {
			t.Fatalf("KnowsModel(%s, %s) = %v, want %v", check.provider, check.model, got, check.want)
		}
	}
	future := pricing.Catalog{Version: "synthetic", Entries: []pricing.Entry{entryWithEffectiveTo(t)}}
	if !future.KnowsModel("anthropic", "claude-opus-5") {
		t.Fatal("bounded entry must still count as known")
	}
}
