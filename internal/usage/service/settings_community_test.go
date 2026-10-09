package service

import (
	"context"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func TestUpdateSettingsAppliesCommunityAutoUpdateOnlyWhenPresent(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	off := false
	update := usage.SettingsUpdate{Sources: usage.DefaultSettings().Sources, ScanIntervalMinutes: 30,
		BackfillDays: 90, CommunityPriceAutoUpdate: &off}
	settings, err := service.UpdateSettings(context.Background(), update)
	if err != nil || settings.CommunityPriceAutoUpdate {
		t.Fatalf("explicit off = %v, %v", settings.CommunityPriceAutoUpdate, err)
	}
	update.CommunityPriceAutoUpdate = nil
	settings, err = service.UpdateSettings(context.Background(), update)
	if err != nil || settings.CommunityPriceAutoUpdate {
		t.Fatalf("omitted field must keep the saved value: %v, %v", settings.CommunityPriceAutoUpdate, err)
	}
}

func TestGetSettingsCarriesCommunityModelsAndMirrorsAutoUpdate(t *testing.T) {
	config := testServiceConfig()
	repository := usableRepository()
	repository.communityModels = []pricing.CommunityModelUsage{{Provider: "openai", Model: "gpt-6-sol", Count: 4}}
	config.Repository = repository
	price := config.PricingUpdater.(*fakePricing)
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := service.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !settings.CommunityPriceAutoUpdate || !settings.Pricing.CommunityTable.AutoUpdate {
		t.Fatalf("autoUpdate = %v / %v", settings.CommunityPriceAutoUpdate, settings.Pricing.CommunityTable.AutoUpdate)
	}
	if len(price.input.CommunityModels) != 1 || price.input.CommunityModels[0].Model != "gpt-6-sol" {
		t.Fatalf("projection input = %#v", price.input.CommunityModels)
	}
	if settings.Pricing.CommunityModels == nil || settings.Pricing.PriceMismatches == nil {
		t.Fatal("community lists must never be null")
	}
}
