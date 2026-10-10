package runtime

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

// 用户在 main 上配过 claude-opus-5-5 → claude-opus-4-8(main 的精选表里没有这个模型)。本版本的
// 精选表收录了它,别名在设置页里被隐藏;切 OTel、改任何设置都不能把它从库里删掉,否则切回 main
// 之后这个模型的调用重新变成未定价,别名也找不回来。

const hiddenAliasKey = "claude-opus-5-5"

func newRealCatalogSettingsService(t *testing.T) (*usageService.Service, *store.Store) {
	t.Helper()
	return newRealCatalogSettingsServiceAt(t, filepath.Join(t.TempDir(), "usage.db"))
}

func newRealCatalogSettingsServiceAt(t *testing.T, path string) (*usageService.Service, *store.Store) {
	t.Helper()
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	settings, err := NewSettingsStore(db, &aliasSinkStub{})
	if err != nil {
		t.Fatal(err)
	}
	pricing, err := NewPricing(&catalogRuntimeStub{catalog: testCatalog(t)})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	service, err := usageService.New(usageService.Config{
		Repository: &projectingRepository{}, ArtifactReader: settingsArtifactReader{},
		SettingsStore: settings, ScanController: settingsScanController{},
		PricingUpdater: pricing, AgentControl: settingsAgentControl{}, OTelControl: acceptingOTelControl{},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, db
}

func seedAliases(t *testing.T, db *store.Store, aliases map[string]string) {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.UpdatedAt = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	settings.Pricing.ModelAliases = aliases
	if err := db.CompareAndSwapSettings(context.Background(), 0, settings); err != nil {
		t.Fatal(err)
	}
}

func storedAliases(t *testing.T, db *store.Store) map[string]string {
	t.Helper()
	snapshot, err := db.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.Settings.Pricing.ModelAliases
}

func TestHiddenAliasSurvivesOTelToggle(t *testing.T) {
	service, db := newRealCatalogSettingsService(t)
	seedAliases(t, db, map[string]string{hiddenAliasKey: "claude-opus-4-8", "mine": "claude-opus-5-5"})
	if _, err := service.SetOTelEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{hiddenAliasKey: "claude-opus-4-8", "mine": "claude-opus-5-5"}
	if got := storedAliases(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored aliases after OTel toggle = %v, want %v", got, want)
	}
}

// 前端每次保存都带上设置页里看到的整份别名(不含被隐藏的那条)。
func TestHiddenAliasSurvivesSettingsSavedFromPage(t *testing.T) {
	service, db := newRealCatalogSettingsService(t)
	ctx := context.Background()
	seedAliases(t, db, map[string]string{hiddenAliasKey: "claude-opus-4-8", "mine": "claude-opus-5-5"})
	page, err := service.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(page.Pricing.ModelAliases, map[string]string{"mine": "claude-opus-5-5"}) {
		t.Fatalf("settings page aliases = %v, the hidden alias must stay hidden", page.Pricing.ModelAliases)
	}
	aliases := map[string]string{"mine": "claude-opus-5-5", "added": "gpt-5.4"}
	updated, err := service.UpdateSettings(ctx, usage.SettingsUpdate{Sources: page.Sources,
		ScanIntervalMinutes: 45, BackfillDays: page.BackfillDays, ModelAliases: aliases})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(updated.Pricing.ModelAliases, aliases) {
		t.Fatalf("returned aliases = %v, want only the visible ones %v", updated.Pricing.ModelAliases, aliases)
	}
	want := map[string]string{hiddenAliasKey: "claude-opus-4-8", "mine": "claude-opus-5-5", "added": "gpt-5.4"}
	if got := storedAliases(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored aliases after saving the page = %v, want %v", got, want)
	}
}
