package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestSettingsUnknownQueueExcludesCommunityPricedModels(t *testing.T) {
	sources := communitySources(t)
	input := pricing.SettingsProjectionInput{At: resolveAt, UnknownModels: []pricing.UnknownModel{
		{Provider: "openai", BillingSurface: "api", Model: "gpt-6-sol", Count: 40},
		{Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex-spark", Count: 7},
	}}
	view, err := pricing.BuildPricingSettingsViewFromSources(sources, input)
	if err != nil {
		t.Fatal(err)
	}
	if view.CatalogVersion != curatedResolveVersion || len(view.UnknownQueue) != 1 ||
		view.UnknownQueue[0].Model != "gpt-5.3-codex-spark" || view.UnknownQueue[0].Count != 7 {
		t.Fatalf("unknown queue = %#v", view.UnknownQueue)
	}
	catalogOnly, err := pricing.BuildPricingSettingsView(sources.Catalog, input)
	if err != nil || len(catalogOnly.UnknownQueue) != 2 {
		t.Fatalf("catalog-only queue = %#v err=%v", catalogOnly.UnknownQueue, err)
	}
}

// Batch 1 的规则不能因换入口丢失:键已是官方模型名(按归一化比较)的别名先去掉,再校验与投影。
func TestSettingsFromSourcesDropsSupersededAliasesFirst(t *testing.T) {
	view, err := pricing.BuildPricingSettingsViewFromSources(communitySources(t), pricing.SettingsProjectionInput{
		At: resolveAt, Aliases: map[string]string{"openai/gpt-curated": "gpt-gap", "my-sol": "gpt-curated"},
	})
	if err != nil || len(view.Aliases) != 1 || view.Aliases[0].Alias != "my-sol" {
		t.Fatalf("aliases=%#v err=%v", view.Aliases, err)
	}
}
