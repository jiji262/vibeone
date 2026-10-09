package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

// 设置行只落用户状态之后,经真实 store 的读写对前端与 RPC 仍要给出完整投影和社区价开关。

type projectingRepository struct{ usageService.Repository }

func (*projectingRepository) UnknownPricingModels(context.Context) ([]pricing.UnknownModel, error) {
	return []pricing.UnknownModel{{Provider: "x", Model: "y", Count: 3, Reason: "no_public_price"}}, nil
}

func (*projectingRepository) CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error) {
	return []pricing.CommunityModelUsage{{Provider: "x", Model: "z", Count: 2}}, nil
}

type projectingPricing struct{ usageService.PricingUpdater }

func (projectingPricing) Project(_ context.Context, input pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error) {
	aliases := make([]pricing.AliasMapping, 0, len(input.Aliases))
	for alias, model := range input.Aliases {
		aliases = append(aliases, pricing.AliasMapping{Alias: alias, CanonicalModel: model})
	}
	return pricing.PricingSettingsView{CatalogVersion: "test", EffectiveAt: input.At, Aliases: aliases,
		UnknownQueue: input.UnknownModels, CommunityModels: input.CommunityModels,
		Community: pricing.CommunityStatus{SHA256: "abc", Entries: 9}}, nil
}

type acceptingOTelControl struct{}

func (acceptingOTelControl) SetEnabled(context.Context, bool) error { return nil }

func newPersistingSettingsService(t *testing.T) *usageService.Service {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	settings, err := NewSettingsStore(db, &aliasSinkStub{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	service, err := usageService.New(usageService.Config{
		Repository: &projectingRepository{}, ArtifactReader: settingsArtifactReader{},
		SettingsStore: settings, ScanController: settingsScanController{},
		PricingUpdater: projectingPricing{}, AgentControl: settingsAgentControl{}, OTelControl: acceptingOTelControl{},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func assertFullSettingsView(t *testing.T, name string, settings usage.Settings, wantAutoUpdate bool) {
	t.Helper()
	view := settings.Pricing
	if settings.CommunityPriceAutoUpdate != wantAutoUpdate || view.CommunityTable.AutoUpdate != wantAutoUpdate {
		t.Fatalf("%s autoUpdate = %v / %v, want %v", name, settings.CommunityPriceAutoUpdate, view.CommunityTable.AutoUpdate, wantAutoUpdate)
	}
	if view.CatalogVersion != "test" || view.ModelAliases["my-model"] != "gpt-6" || view.CommunityTable.SHA256 != "abc" ||
		len(view.UnknownModels) != 1 || view.UnknownModels[0].Count != 3 || view.UnknownModels[0].Reason != "no_public_price" ||
		len(view.CommunityModels) != 1 || view.CommunityModels[0].Count != 2 {
		t.Fatalf("%s pricing projection incomplete: %#v", name, view)
	}
}

func TestSettingsRPCStillCarriesProjectionAfterPersistingOnlyUserState(t *testing.T) {
	service := newPersistingSettingsService(t)
	ctx := context.Background()
	off := false
	update := usage.SettingsUpdate{Sources: usage.DefaultSettings().Sources, ScanIntervalMinutes: 45, BackfillDays: 21,
		ModelAliases: map[string]string{"my-model": "gpt-6"}, CommunityPriceAutoUpdate: &off}
	updated, err := service.UpdateSettings(ctx, update)
	if err != nil {
		t.Fatal(err)
	}
	assertFullSettingsView(t, "UpdateSettings", updated, false)
	if _, err := service.SetOTelEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	got, err := service.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertFullSettingsView(t, "GetSettings after persistOTel", got, false)
	if got.OTelEnabled || got.ScanIntervalMinutes != 45 || got.BackfillDays != 21 {
		t.Fatalf("user state after persistOTel = %#v", got)
	}
	update.CommunityPriceAutoUpdate = nil
	if updated, err = service.UpdateSettings(ctx, update); err != nil {
		t.Fatal(err)
	}
	assertFullSettingsView(t, "UpdateSettings without flag", updated, false)
}
