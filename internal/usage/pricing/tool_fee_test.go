package pricing_test

import (
	"bytes"
	"testing"

	"cursor/internal/usage/pricing"
)

func TestEmbeddedCatalogExplicitlyDeclaresUnknownToolRates(t *testing.T) {
	catalog := loadCatalog(t)
	for _, entry := range catalog.Entries {
		if entry.Rates.Tool != nil {
			t.Fatalf("unexpected embedded tool rate for %s", entry.CanonicalModel)
		}
	}
	payload := catalogJSON(t, catalog)
	if got := bytes.Count(payload, []byte(`"tool":null`)); got != len(catalog.Entries) {
		t.Fatalf("explicit null tool rates = %d, entries = %d", got, len(catalog.Entries))
	}
}

func TestToolFeesArePricedPerAttempt(t *testing.T) {
	catalog := loadCatalog(t)
	entry, found := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex", At: catalogDate})
	if !found {
		t.Fatal("missing tool fee fixture model")
	}
	rate := "0.01"
	entry.Rates.Tool = &rate
	result := pricing.Estimate(pricing.Catalog{Version: "tool-fee", Entries: []pricing.Entry{entry}}, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: entry.CanonicalModel, At: catalogDate,
		Usage: known(0, 0, 0, 0, 0, 0, 0), ToolCalls: 2,
	})
	assertExactCost(t, result, costExpectation{microUSD: 20_000, nanoUSD: 20_000_000})
}

func TestPositiveToolUsageWithoutOfficialRateIsUnknown(t *testing.T) {
	catalog := loadCatalog(t)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex", At: catalogDate,
		Usage: known(0, 0, 0, 0, 0, 0, 0), ToolCalls: 1,
	})
	if result.Coverage || result.CostMicroUSD != nil || result.Rule != "rate_unavailable" {
		t.Fatalf("unpriced tool fee result = %#v", result)
	}
}

func TestNegativeToolUsageIsInvalid(t *testing.T) {
	catalog := loadCatalog(t)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex", At: catalogDate,
		Usage: known(0, 0, 0, 0, 0, 0, 0), ToolCalls: -1,
	})
	if result.Coverage || result.Rule != "invalid_token_usage" {
		t.Fatalf("negative tool usage result = %#v", result)
	}
}
