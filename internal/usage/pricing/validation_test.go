package pricing_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

func TestParseCatalogRejectsUnknownSchemaFields(t *testing.T) {
	raw := catalogJSON(t, loadCatalog(t))
	raw = append(raw[:len(raw)-1], []byte(`,"unexpected":true}`)...)
	if _, err := pricing.ParseCatalog(raw); err == nil {
		t.Fatal("unknown schema field was accepted")
	}
}

func TestParseCatalogRejectsDuplicateJSONKeys(t *testing.T) {
	raw := catalogJSON(t, loadCatalog(t))
	raw = append([]byte(`{"version":"duplicate",`), raw[1:]...)
	if _, err := pricing.ParseCatalog(raw); err == nil {
		t.Fatal("duplicate top-level JSON key was accepted")
	}
}

func TestParseCatalogRejectsCaseVariantSchemaFields(t *testing.T) {
	raw := string(catalogJSON(t, loadCatalog(t)))
	tests := []struct{ name, from, to string }{
		{"entry", `"provider":`, `"Provider":`},
		{"rates", `"input":`, `"Input":`},
		{"long context", `"thresholdTokens":`, `"ThresholdTokens":`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mutated := []byte(strings.Replace(raw, test.from, test.to, 1))
			if _, err := pricing.ParseCatalog(mutated); err == nil {
				t.Fatalf("case-variant field %s was accepted", test.to)
			}
		})
	}
}

func TestParseCatalogRejectsInvalidOfficialSources(t *testing.T) {
	tests := []struct {
		name, provider, source string
	}{
		{"non HTTPS", "openai", "http://developers.openai.com/api/docs/models/x"},
		{"wrong OpenAI host", "openai", "https://openai.com.evil.example/models/x"},
		{"wrong Anthropic host", "anthropic", "https://claude.example.com/pricing"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := oneEntryCatalog(test.provider)
			catalog.Entries[0].SourceURL = test.source
			catalog.Entries[0].SourceURLs = nil
			if _, err := pricing.ParseCatalog(catalogJSON(t, catalog)); err == nil {
				t.Fatalf("invalid source accepted: %s", test.source)
			}
		})
	}
}

func TestParseCatalogRejectsInvalidEffectiveRangesAndOverlap(t *testing.T) {
	catalog := oneEntryCatalog("openai")
	entry := catalog.Entries[0]
	endsAtStart := entry.EffectiveFrom
	catalog.Entries[0].EffectiveTo = &endsAtStart
	if _, err := pricing.ParseCatalog(catalogJSON(t, catalog)); err == nil {
		t.Fatal("non-positive effective interval accepted")
	}

	catalog = oneEntryCatalog("openai")
	duplicate := catalog.Entries[0]
	duplicate.EffectiveFrom = duplicate.EffectiveFrom.Add(time.Hour)
	catalog.Entries = append(catalog.Entries, duplicate)
	if _, err := pricing.ParseCatalog(catalogJSON(t, catalog)); err == nil {
		t.Fatal("overlapping route/model interval accepted")
	}
}

func TestParseCatalogRejectsCanonicalAndAliasConflicts(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*pricing.Catalog)
	}{
		{"duplicate alias", func(c *pricing.Catalog) { c.Entries[0].Aliases = []string{"a", "a"} }},
		{"canonical as alias", func(c *pricing.Catalog) { c.Entries[0].Aliases = []string{c.Entries[0].CanonicalModel} }},
		{"cross-model conflict", func(c *pricing.Catalog) {
			other := c.Entries[0]
			other.CanonicalModel = "other-model"
			other.Aliases = []string{c.Entries[0].CanonicalModel}
			c.Entries = append(c.Entries, other)
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := oneEntryCatalog("openai")
			test.mutate(&catalog)
			if _, err := pricing.ParseCatalog(catalogJSON(t, catalog)); err == nil {
				t.Fatal("catalog identity conflict accepted")
			}
		})
	}
}

func oneEntryCatalog(provider string) pricing.Catalog {
	input, output := "1", "2"
	host := "https://developers.openai.com/api/docs/models/test-model"
	if provider == "anthropic" {
		host = "https://platform.claude.com/docs/en/about-claude/pricing"
	}
	return pricing.Catalog{Version: "2026-01-01", Entries: []pricing.Entry{{
		Provider: provider, BillingSurface: "api", Region: "global", Tier: "default",
		CanonicalModel: "test-model", Aliases: []string{"test-alias"}, Family: "test-family",
		EffectiveFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Currency: "USD", Unit: "USD/MTok", ToolUnit: "USD/call",
		Rates: pricing.Rates{Input: &input, Output: &output}, SourceURL: host,
	}}}
}

func catalogJSON(t *testing.T, catalog pricing.Catalog) []byte {
	t.Helper()
	raw, err := json.Marshal(catalog)
	if err != nil {
		t.Fatalf("marshal catalog: %v", err)
	}
	return raw
}

func assertErrorContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want containing %q", err, want)
	}
}
