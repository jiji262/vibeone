package usage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSettingsRoundTripsReadOnlyAutoRoots(t *testing.T) {
	var settings Settings
	fixture := `{"sources":{"claudeCode":{"enabled":true,"autoRoots":["/auto"]},"codex":{"enabled":true,"roots":["/custom"]}}}`
	if err := json.Unmarshal([]byte(fixture), &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if got := settings.Sources.ClaudeCode.AutoRoots; len(got) != 1 || got[0] != "/auto" {
		t.Fatalf("auto roots = %#v", got)
	}
	encoded, err := json.Marshal(settings)
	if err != nil || !strings.Contains(string(encoded), `"autoRoots":["/auto"]`) {
		t.Fatalf("settings auto roots must round-trip: %s (%v)", encoded, err)
	}
}

func TestSettingsUpdateRejectsReadOnlyAutoRoots(t *testing.T) {
	var update SettingsUpdate
	fixture := `{"sources":{"claudeCode":{"autoRoots":["/auto"]},"codex":{}},"scanIntervalMinutes":30,"backfillDays":90}`
	if err := json.Unmarshal([]byte(fixture), &update); err == nil {
		t.Fatal("settings update must reject read-only autoRoots")
	}
}

func TestPriceEntrySummaryExposesOfficialRatesAndModelMapping(t *testing.T) {
	rate := "3.00"
	entry := PriceEntrySummary{
		Provider: "anthropic", Model: "claude-opus", Rates: PriceRates{Input: &rate, CacheRead: &rate,
			CacheWrite: &rate, CacheWrite5m: &rate, CacheWrite1h: &rate, Output: &rate},
		SourceURL: "https://example.com/pricing", EffectiveFrom: "2026-01-01", EffectiveTo: "2026-12-31",
	}
	model := CatalogModelOption{Provider: "anthropic", Model: "claude-opus", CanonicalModel: "claude-opus-4", Value: "anthropic:claude-opus-4"}
	encoded, err := json.Marshal(entry)
	if err != nil || !strings.Contains(string(encoded), `"sourceUrl":"https://example.com/pricing"`) || model.CanonicalModel == "" || model.Value == "" {
		t.Fatalf("pricing display contract is incomplete: %s (%v)", encoded, err)
	}
}

func TestNormalizeSettingsNormalizesPricingTimes(t *testing.T) {
	local := time.Date(2026, 8, 9, 8, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	settings := Settings{Pricing: PricingSettingsView{EffectiveAt: local, CurrentPrices: []PriceEntrySummary{{EffectiveAt: local}}}}
	if err := NormalizeSettings(&settings); err != nil {
		t.Fatal(err)
	}
	if settings.Pricing.EffectiveAt.Location() != time.UTC || settings.Pricing.CurrentPrices[0].EffectiveAt.Location() != time.UTC {
		t.Fatal("pricing times must normalize to UTC")
	}
}

func TestPriceEntrySummaryPreservesNullableToolFee(t *testing.T) {
	entry := PriceEntrySummary{Rates: PriceRates{Tool: nil}, ToolUnit: "USD/call"}
	encoded, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"tool":null`) || !strings.Contains(string(encoded), `"toolUnit":"USD/call"`) {
		t.Fatalf("tool fee JSON = %s", encoded)
	}
	var settings Settings
	fixture := `{"pricing":{"currentPrices":[{"rates":{"tool":null},"toolUnit":"USD/call"}]}}`
	if err := json.Unmarshal([]byte(fixture), &settings); err != nil {
		t.Fatalf("decode tool fee settings: %v", err)
	}
}
