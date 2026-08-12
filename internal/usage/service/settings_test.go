package service

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func TestGetSettingsUsesDefaultsAndMapsPricingProjection(t *testing.T) {
	config := testServiceConfig()
	price := config.PricingUpdater.(*fakePricing)
	price.view = pricing.PricingSettingsView{
		CatalogVersion: "2026-08-09",
		EffectiveAt:    config.Now(),
		OfficialModels: []pricing.OfficialModelOption{{
			Provider: "openai", BillingSurface: "responses", CanonicalModel: "gpt-5.6",
			Rates:         pricing.Rates{Input: stringPointer("2.00"), Output: stringPointer("12.00"), Tool: stringPointer("10.00")},
			ToolUnit:      "USD/call",
			EffectiveFrom: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), SourceURL: "https://openai.com/api/pricing/",
		}},
		Aliases:      []pricing.AliasMapping{{Alias: "local-gpt", CanonicalModel: "gpt-5.6"}},
		UnknownQueue: []pricing.UnknownModel{{Provider: "openai", Model: "future-model"}},
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := service.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !settings.Sources.ClaudeCode.Enabled || !settings.Sources.Codex.Enabled || !settings.OTelEnabled {
		t.Fatalf("defaults = %#v", settings)
	}
	if len(settings.Pricing.OfficialModels) != 1 || settings.Pricing.OfficialModels[0].Value != "gpt-5.6" {
		t.Fatalf("options = %#v", settings.Pricing)
	}
	if settings.Pricing.CurrentPrices[0].Rates.Input == nil || *settings.Pricing.CurrentPrices[0].Rates.Input != "2.00" {
		t.Fatalf("rates = %#v", settings.Pricing.CurrentPrices)
	}
	if settings.Pricing.CurrentPrices[0].Rates.Tool == nil || settings.Pricing.CurrentPrices[0].ToolUnit != "USD/call" {
		t.Fatalf("tool pricing = %#v", settings.Pricing.CurrentPrices[0])
	}
	if settings.Pricing.ModelAliases["local-gpt"] != "gpt-5.6" || settings.Pricing.UnknownModels[0].Model != "future-model" {
		t.Fatalf("pricing = %#v", settings.Pricing)
	}
}

func TestPricingProjectionRejectsZeroOrInconsistentEffectiveTime(t *testing.T) {
	config := testServiceConfig()
	config.PricingUpdater.(*fakePricing).view.EffectiveAt = time.Time{}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetSettings(context.Background()); err == nil {
		t.Fatal("expected zero effective time rejection")
	}
	view := usage.PricingSettingsView{
		CatalogVersion: "v1", EffectiveAt: time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
		ModelAliases:  map[string]string{},
		CurrentPrices: []usage.PriceEntrySummary{{EffectiveAt: time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)}},
	}
	if err := validateProjectedPricing(view); err == nil {
		t.Fatal("expected inconsistent current price time rejection")
	}
}

func TestUpdateSettingsRebasesAfterCASAndPreservesAutoRootsAndOTel(t *testing.T) {
	config := testServiceConfig()
	store := config.SettingsStore.(*memorySettingsStore)
	store.exists, store.revision, store.conflicts = true, 4, 1
	store.settings = usage.DefaultSettings()
	store.settings.Sources.ClaudeCode.AutoRoots = []string{"/detected/claude"}
	store.settings.OTelEnabled = false
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	update := usage.SettingsUpdate{
		Sources: usage.ToolSources{
			ClaudeCode: usage.SourceSettings{Enabled: false, Roots: []string{"/custom/claude"}},
			Codex:      usage.SourceSettings{Enabled: true, Roots: []string{"/custom/codex"}},
		},
		ScanIntervalMinutes: 45, BackfillDays: 120,
		ModelAliases: map[string]string{"local": "gpt-5.6"},
	}
	settings, err := service.UpdateSettings(context.Background(), update)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Sources.ClaudeCode.Enabled || settings.OTelEnabled || settings.ScanIntervalMinutes != 45 {
		t.Fatalf("settings = %#v", settings)
	}
	if got := settings.Sources.ClaudeCode.AutoRoots; len(got) != 1 || got[0] != "/detected/claude" {
		t.Fatalf("auto roots = %v", got)
	}
	if store.revision != 6 {
		t.Fatalf("revision = %d", store.revision)
	}
}

func TestUpdateSettingsRejectsReadOnlyAutoRoots(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	update := usage.SettingsUpdate{Sources: usage.ToolSources{ClaudeCode: usage.SourceSettings{AutoRoots: []string{"/inject"}}}}
	if _, err := service.UpdateSettings(context.Background(), update); err == nil {
		t.Fatal("expected read-only root rejection")
	}
}

func TestUpdateSettingsWithoutAliasesPreservesExistingMappings(t *testing.T) {
	config := testServiceConfig()
	store := config.SettingsStore.(*memorySettingsStore)
	store.exists = true
	store.settings = usage.DefaultSettings()
	store.settings.Pricing.ModelAliases = map[string]string{"local": "gpt-5.6"}
	config.PricingUpdater.(*fakePricing).view.Aliases = []pricing.AliasMapping{{Alias: "local", CanonicalModel: "gpt-5.6"}}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	update := usage.SettingsUpdate{Sources: usage.DefaultSettings().Sources, ScanIntervalMinutes: 30, BackfillDays: 90}
	settings, err := service.UpdateSettings(context.Background(), update)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Pricing.ModelAliases["local"] != "gpt-5.6" {
		t.Fatalf("aliases = %#v", settings.Pricing.ModelAliases)
	}
}

func stringPointer(value string) *string { return &value }
