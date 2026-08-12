package usage

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPricingSettingsAndAliasUpdateWireContract(t *testing.T) {
	var update SettingsUpdate
	if err := json.Unmarshal([]byte(`{"sources":{"claudeCode":{},"codex":{}},"scanIntervalMinutes":30,"backfillDays":90,"modelAliases":{"legacy-opus":"claude-opus"}}`), &update); err != nil {
		t.Fatalf("decode settings update: %v", err)
	}
	if err := ValidateSettingsUpdate(update); err != nil {
		t.Fatalf("validate settings update: %v", err)
	}
	settings := Settings{Pricing: PricingSettingsView{
		CatalogVersion: "2026-08", EffectiveAt: time.Now().UTC(),
		OfficialModels: []CatalogModelOption{{Provider: "anthropic", Model: "claude-opus"}},
		CurrentPrices:  []PriceEntrySummary{{Provider: "anthropic", Model: "claude-opus"}},
		ModelAliases:   map[string]string{"legacy-opus": "claude-opus"},
		UnknownModels:  []UnknownModel{{Model: "future-model"}},
	}}
	if settings.Pricing.CatalogVersion == "" || len(settings.Pricing.OfficialModels) != 1 {
		t.Fatal("settings must expose pricing catalog view")
	}
}

func TestPricingModeAndScanRequestValidation(t *testing.T) {
	filter := DashboardFilter{}
	NormalizeDashboardFilterUTC(&filter)
	if filter.PricingMode != PricingModeSnapshot {
		t.Fatalf("default pricing mode = %q", filter.PricingMode)
	}
	filter.PricingMode = "invalid"
	if err := ValidateDashboardFilter(filter); err == nil {
		t.Fatal("unknown pricing mode must be rejected")
	}
	if err := ValidateScanRequest(ScanRequest{SourceIDs: []string{SourceCodex}, Mode: ScanModeRebuildIndex}); err != nil {
		t.Fatalf("rebuild-index scan rejected: %v", err)
	}
	if err := ValidateScanRequest(ScanRequest{Mode: "unknown"}); err == nil {
		t.Fatal("unknown scan mode must be rejected")
	}
}

func TestSettingsUpdateRejectsInvalidModelAliases(t *testing.T) {
	for _, aliases := range []map[string]string{{"": "model"}, {"legacy": ""}} {
		if err := ValidateSettingsUpdate(SettingsUpdate{ModelAliases: aliases}); err == nil {
			t.Fatal("empty model alias endpoint must be rejected")
		}
	}
}
