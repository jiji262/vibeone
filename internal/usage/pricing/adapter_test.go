package pricing_test

import (
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func TestToUsagePricingSettingsViewMapsRootContract(t *testing.T) {
	catalog := loadCatalog(t)
	local := catalogDate.In(time.FixedZone("UTC+8", 8*60*60))
	projected, err := pricing.BuildPricingSettingsView(catalog, pricing.SettingsProjectionInput{
		At: local, Aliases: map[string]string{"local-opus": "claude-opus-4-8"},
		UnknownModels: []pricing.UnknownModel{{Provider: "openai", Model: "future-model"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	view := pricing.ToUsagePricingSettingsView(projected)
	assertRootPricingMetadata(t, view, catalog.Version)
	assertRootPricingAliases(t, view)
	assertRootPricingEntry(t, rootPriceFor(t, view.CurrentPrices, "gpt-5.6-terra"))
	assertRootPricingOption(t, rootOptionFor(t, view.OfficialModels, "gpt-5.6-terra"))
}

func assertRootPricingMetadata(t *testing.T, view usage.PricingSettingsView, version string) {
	t.Helper()
	if view.CatalogVersion != version || !view.EffectiveAt.Equal(catalogDate) || view.EffectiveAt.Location() != time.UTC {
		t.Fatalf("root metadata = %#v", view)
	}
}

func assertRootPricingAliases(t *testing.T, view usage.PricingSettingsView) {
	t.Helper()
	if view.ModelAliases["local-opus"] != "claude-opus-4-8" || view.UnknownModels[0].Model != "future-model" {
		t.Fatalf("root aliases/unknowns = %#v", view)
	}
}

func assertRootPricingEntry(t *testing.T, price usage.PriceEntrySummary) {
	t.Helper()
	if price.Rates.Input == nil || *price.Rates.Input != "2" || price.EffectiveFrom == "" {
		t.Fatalf("root price = %#v", price)
	}
}

func assertRootPricingOption(t *testing.T, option usage.CatalogModelOption) {
	t.Helper()
	if option.Model != "gpt-5.6-terra" || option.Value != "gpt-5.6-terra" {
		t.Fatalf("root option = %#v", option)
	}
}

func rootPriceFor(t *testing.T, prices []usage.PriceEntrySummary, model string) usage.PriceEntrySummary {
	t.Helper()
	for _, price := range prices {
		if price.Model == model {
			return price
		}
	}
	t.Fatalf("missing root price for %s", model)
	return usage.PriceEntrySummary{}
}

func rootOptionFor(t *testing.T, options []usage.CatalogModelOption, model string) usage.CatalogModelOption {
	t.Helper()
	for _, option := range options {
		if option.CanonicalModel == model {
			return option
		}
	}
	t.Fatalf("missing root option for %s", model)
	return usage.CatalogModelOption{}
}
