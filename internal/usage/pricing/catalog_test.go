package pricing_test

import (
	"strings"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

func TestEmbeddedCatalogMatchesExactModelsAndExplicitAliases(t *testing.T) {
	catalog := loadCatalog(t)
	at := time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)

	exact, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8", At: at})
	if !ok || exact.CanonicalModel != "claude-opus-4-8" {
		t.Fatalf("exact lookup = %#v, %v", exact, ok)
	}
	alias, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8-20260617", At: at})
	if !ok || alias.CanonicalModel != exact.CanonicalModel {
		t.Fatalf("alias lookup = %#v, %v", alias, ok)
	}
	if _, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4", At: at}); ok {
		t.Fatal("family-like prefix must not fuzzy-match a catalog model")
	}
	if _, ok := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex-spark", At: at}); ok {
		t.Fatal("unpriced Spark must not be represented as an official priced entry")
	}
}

func TestEmbeddedCatalogSelectsSonnet5EffectivePrice(t *testing.T) {
	catalog := loadCatalog(t)
	promoAt := time.Date(2026, 8, 31, 23, 59, 59, 0, time.UTC)
	standardAt := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	promo, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5", At: promoAt})
	if !ok || rate(promo.Rates.Input) != "2" || rate(promo.Rates.Output) != "10" {
		t.Fatalf("promo entry = %#v, %v", promo, ok)
	}
	standard, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5", At: standardAt})
	if !ok || rate(standard.Rates.Input) != "3" || rate(standard.Rates.Output) != "15" {
		t.Fatalf("standard entry = %#v, %v", standard, ok)
	}
}

func TestEmbeddedCatalogContainsRequiredOfficialRates(t *testing.T) {
	catalog := loadCatalog(t)
	at := time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)
	wants := []struct {
		provider, model                              string
		input, read, write, write5m, write1h, output string
	}{
		{"anthropic", "claude-fable-5", "10", "1", "", "12.5", "20", "50"},
		{"anthropic", "claude-opus-5", "5", "0.5", "", "6.25", "10", "25"},
		{"anthropic", "claude-sonnet-5", "2", "0.2", "", "2.5", "4", "10"},
		{"anthropic", "claude-haiku-4-5", "1", "0.1", "", "1.25", "2", "5"},
		{"openai", "gpt-5.6-sol", "5", "0.5", "6.25", "", "", "30"},
		{"openai", "gpt-5.6-terra", "2", "0.2", "2.5", "", "", "12"},
		{"openai", "gpt-5.6-luna", "0.2", "0.02", "0.25", "", "", "1.2"},
		{"openai", "gpt-5.3-codex", "1.75", "0.175", "", "", "", "14"},
		{"openai", "gpt-5.1-codex-mini", "0.25", "0.025", "", "", "", "2"},
	}
	for _, want := range wants {
		entry, ok := catalog.Lookup(pricing.LookupInput{Provider: want.provider, BillingSurface: "api", Model: want.model, At: at})
		if !ok {
			t.Fatalf("missing %s/%s", want.provider, want.model)
		}
		assertRequiredRates(t, want.model, entry, []string{want.input, want.read, want.write, want.write5m, want.write1h, want.output})
		assertOfficialProvenance(t, want.provider, want.model, entry)
	}
}

func assertRequiredRates(t *testing.T, model string, entry pricing.Entry, expected []string) {
	t.Helper()
	got := []string{rate(entry.Rates.Input), rate(entry.Rates.CacheRead), rate(entry.Rates.CacheWrite), rate(entry.Rates.CacheWrite5m), rate(entry.Rates.CacheWrite1h), rate(entry.Rates.Output)}
	for index := range got {
		if got[index] != expected[index] {
			t.Fatalf("%s rates = %v, want %v", model, got, expected)
		}
	}
}

func assertOfficialProvenance(t *testing.T, provider, model string, entry pricing.Entry) {
	t.Helper()
	if entry.SourceURL == "" || entry.Currency != "USD" || entry.Unit != "USD/MTok" {
		t.Fatalf("%s missing pricing provenance: %#v", model, entry)
	}
	prefixes := map[string]string{"anthropic": "https://platform.claude.com/", "openai": "https://developers.openai.com/"}
	if !strings.HasPrefix(entry.SourceURL, prefixes[provider]) {
		t.Fatalf("%s source is not official: %s", provider, entry.SourceURL)
	}
}

func TestLookupReturnsDeepCopyOfBillingEntry(t *testing.T) {
	catalog := loadCatalog(t)
	entry, _ := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate})
	*entry.Rates.Input = "999"
	entry.Aliases[0] = "mutated"
	entry.SourceURLs = append(entry.SourceURLs, "https://example.com")
	entry.LongContext.InputMultiplier = "999"

	fresh, _ := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate})
	if rate(fresh.Rates.Input) != "5" || fresh.Aliases[0] == "mutated" {
		t.Fatalf("lookup leaked rate/alias mutation: %#v", fresh)
	}
	if fresh.LongContext.InputMultiplier != "2" || len(fresh.SourceURLs) != len(entry.SourceURLs)-1 {
		t.Fatalf("lookup leaked nested mutation: %#v", fresh)
	}
	sonnet, _ := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5", At: catalogDate})
	*sonnet.EffectiveTo = sonnet.EffectiveFrom
	unchanged, _ := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5", At: catalogDate})
	if !unchanged.EffectiveTo.After(unchanged.EffectiveFrom) {
		t.Fatal("lookup leaked effective date pointer mutation")
	}
}

func loadCatalog(t *testing.T) pricing.Catalog {
	t.Helper()
	catalog, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatalf("load embedded catalog: %v", err)
	}
	if catalog.Version != "2026-08-09" {
		t.Fatalf("catalog version = %q", catalog.Version)
	}
	return catalog
}

func rate(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
