package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestBuildPricingSettingsViewProjectsCatalogAliasesAndUnknownQueue(t *testing.T) {
	catalog := loadCatalog(t)
	input := pricing.SettingsProjectionInput{
		At:      catalogDate,
		Aliases: map[string]string{"my-opus": "claude-opus-4-8"},
		UnknownModels: []pricing.UnknownModel{
			{Provider: "anthropic", BillingSurface: "api", Model: "my-opus", Count: 2},
			{Provider: "openai", BillingSurface: "api", Model: "mystery", Count: 3},
		},
	}
	view, err := pricing.BuildPricingSettingsView(catalog, input)
	if err != nil {
		t.Fatalf("build pricing settings: %v", err)
	}
	if view.CatalogVersion != catalog.Version || len(view.OfficialModels) == 0 {
		t.Fatalf("incomplete settings projection: %#v", view)
	}
	if len(view.Aliases) != 1 || view.Aliases[0].CanonicalModel != "claude-opus-4-8" {
		t.Fatalf("aliases = %#v", view.Aliases)
	}
	if len(view.UnknownQueue) != 1 || view.UnknownQueue[0].Model != "mystery" {
		t.Fatalf("resolved alias remained in unknown queue: %#v", view.UnknownQueue)
	}
	assertModelPrice(t, view, modelPriceExpectation{model: "gpt-5.6-terra", input: "2", output: "12"})
}

func TestAliasTargetsMustBeCurrentCanonicalIDs(t *testing.T) {
	catalog := loadCatalog(t)
	invalidTargets := []string{"claude-opus-4-8-20260617", "claude-opus-4", "missing"}
	for _, target := range invalidTargets {
		_, err := pricing.BuildPricingSettingsView(catalog, pricing.SettingsProjectionInput{
			At: catalogDate, Aliases: map[string]string{"custom": target},
		})
		if err == nil {
			t.Fatalf("alias target %q was accepted", target)
		}
	}
}

// 别名键与官方模型名(含归一化后的带前缀写法)相同时,官方条目永远优先、别名不起作用。
// 投影里去掉它,而不是让整个设置页报错。精选表新收录某个模型后,用户此前为它配的别名就是这种情形。
func TestAliasKeysNamingOfficialIdentifiersAreDropped(t *testing.T) {
	catalog := loadCatalog(t)
	for _, alias := range []string{"claude-opus-4-8", "claude-opus-4-8-20260617", "anthropic/claude-opus-4-8"} {
		aliases := map[string]string{alias: "claude-opus-5", "my-opus": "claude-opus-4-8"}
		view, err := pricing.BuildPricingSettingsView(catalog, pricing.SettingsProjectionInput{At: catalogDate, Aliases: aliases})
		if err != nil {
			t.Fatalf("alias %q broke the settings projection: %v", alias, err)
		}
		if len(view.Aliases) != 1 || view.Aliases[0].Alias != "my-opus" || len(aliases) != 2 {
			t.Fatalf("alias %q survived the projection or caller map mutated: %#v / %v", alias, view.Aliases, aliases)
		}
		entry, found := pricing.ResolveModel(catalog, pricing.ResolveInput{Provider: "anthropic",
			BillingSurface: "api", Model: alias, At: catalogDate, Aliases: aliases})
		if !found || entry.CanonicalModel != "claude-opus-4-8" {
			t.Fatalf("official identifier %q was shadowed: %#v", alias, entry)
		}
	}
}

func TestAliasKeysNamingFutureOfficialIdentifiersAreDropped(t *testing.T) {
	catalog := loadCatalog(t)
	future := catalog.Entries[0]
	future.CanonicalModel = "future-model"
	future.Aliases = []string{"future-model-latest"}
	future.EffectiveFrom = catalogDate.AddDate(1, 0, 0)
	future.EffectiveTo = nil
	catalog.Entries = append(catalog.Entries, future)
	for _, alias := range []string{future.CanonicalModel, future.Aliases[0]} {
		view, err := pricing.BuildPricingSettingsView(catalog, pricing.SettingsProjectionInput{
			At: catalogDate, Aliases: map[string]string{alias: "claude-opus-4-8"},
		})
		if err != nil || len(view.Aliases) != 0 {
			t.Fatalf("future official identifier %q: aliases=%#v err=%v", alias, view.Aliases, err)
		}
	}
}

// 回归:升级到 2026-10-09 版后,用户为 claude-opus-5-5 配过的别名不得让设置页报错。
func TestAliasForNewlyCatalogedModelDoesNotBreakSettings(t *testing.T) {
	view, err := pricing.BuildPricingSettingsView(loadCatalog(t), pricing.SettingsProjectionInput{
		At: lateCatalogDate, Aliases: map[string]string{"claude-opus-5-5": "claude-opus-5"},
	})
	if err != nil || len(view.Aliases) != 0 {
		t.Fatalf("superseded alias = %#v, %v", view.Aliases, err)
	}
}

func TestResolveModelAliasKeepsProviderAndRouteIdentity(t *testing.T) {
	catalog := loadCatalog(t)
	input := pricing.ResolveInput{
		Provider: "anthropic", BillingSurface: "api", Model: "my-opus", At: catalogDate,
		Aliases: map[string]string{"my-opus": "claude-opus-4-8"},
	}
	entry, ok := pricing.ResolveModel(catalog, input)
	if !ok || entry.Provider != "anthropic" || entry.CanonicalModel != "claude-opus-4-8" {
		t.Fatalf("resolved entry = %#v, %v", entry, ok)
	}
	input.Provider = "openai"
	if _, ok := pricing.ResolveModel(catalog, input); ok {
		t.Fatal("alias resolution crossed provider identity")
	}
}

type modelPriceExpectation struct {
	model  string
	input  string
	output string
}

func assertModelPrice(t *testing.T, view pricing.PricingSettingsView, want modelPriceExpectation) {
	t.Helper()
	for _, option := range view.OfficialModels {
		if option.CanonicalModel == want.model {
			if rate(option.Rates.Input) != want.input || rate(option.Rates.Output) != want.output {
				t.Fatalf("%s rates = %#v", want.model, option.Rates)
			}
			return
		}
	}
	t.Fatalf("model option %q missing", want.model)
}
