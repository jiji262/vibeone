package pricing

import (
	"testing"
	"time"
)

var projectionAt = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

func mustCommunityTable(t *testing.T, payload []byte) *CommunityTable {
	t.Helper()
	table, _, err := ParseCommunityTable(payload)
	if err != nil {
		t.Fatal(err)
	}
	return &table
}

// openAIEntry 以内置精选表里的一条 openai 条目为模子,改成默认路由上的指定模型与价格。
func openAIEntry(t *testing.T, model, input, output string) Entry {
	t.Helper()
	for _, entry := range mustEmbeddedCatalog(t).Entries {
		if entry.Provider == "openai" {
			copy := cloneEntry(entry)
			copy.CanonicalModel, copy.Aliases = model, nil
			copy.Region, copy.Tier = "", ""
			copy.EffectiveFrom, copy.EffectiveTo = projectionAt.Add(-48*time.Hour), nil
			copy.Rates = Rates{Input: &input, Output: &output}
			copy.LongContext = nil
			return copy
		}
	}
	t.Fatal("embedded catalog has no openai entry")
	return Entry{}
}

func TestSettingsViewClassifiesUnknownModelsAndKeepsCounts(t *testing.T) {
	retired := openAIEntry(t, "gpt-fixture-retired", "1", "2")
	ended := projectionAt.Add(-24 * time.Hour)
	retired.EffectiveTo = &ended
	catalog := Catalog{Version: mustEmbeddedCatalog(t).Version, Entries: []Entry{retired}}
	view, err := BuildPricingSettingsViewFromSources(Sources{Catalog: catalog}, SettingsProjectionInput{At: projectionAt,
		UnknownModels: []UnknownModel{
			{Provider: "openai", BillingSurface: retired.BillingSurface, Model: retired.CanonicalModel, Count: 3},
			{Provider: "openai", BillingSurface: retired.BillingSurface, Model: "codex-auto-review", Count: 7},
		}})
	if err != nil {
		t.Fatal(err)
	}
	byModel := map[string]UnknownModel{}
	for _, model := range view.UnknownQueue {
		byModel[model.Model] = model
	}
	if got := byModel[retired.CanonicalModel]; got.Reason != UnknownReasonOther || got.Count != 3 {
		t.Fatalf("retired model = %#v", got)
	}
	if got := byModel["codex-auto-review"]; got.Reason != UnknownReasonNoPublicPrice || got.Count != 7 {
		t.Fatalf("unpublished model = %#v", got)
	}
}

func TestSettingsViewListsCuratedCommunityMismatchesOncePerModel(t *testing.T) {
	stale := openAIEntry(t, "gpt-fixture-stale", "5", "30")
	priority := cloneEntry(stale)
	priority.Tier = "priority"
	same := openAIEntry(t, "gpt-fixture-same", "1", "2.000")
	catalog := Catalog{Version: "2026-10-09", Entries: []Entry{stale, priority, same}}
	community := mustCommunityTable(t, communityFixtureWith(t, MinCommunityEntries, "pad", map[string]any{
		stale.CanonicalModel: map[string]any{"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05},
		same.CanonicalModel: map[string]any{"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06},
	}))
	view, err := BuildPricingSettingsViewFromSources(Sources{Catalog: catalog, Community: community},
		SettingsProjectionInput{At: projectionAt})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.PriceMismatches) != 1 || view.PriceMismatches[0].Model != stale.CanonicalModel {
		t.Fatalf("mismatches = %#v", view.PriceMismatches)
	}
	got := view.PriceMismatches[0]
	communityInput, err := parseNanoRate(*got.CommunityRates.Input)
	if err != nil || *got.CatalogRates.Input != "5" || communityInput != 4_000 {
		t.Fatalf("mismatch rates = %#v / %#v", got.CatalogRates, got.CommunityRates)
	}
	catalogOnly, err := BuildPricingSettingsView(catalog, SettingsProjectionInput{At: projectionAt})
	if err != nil || catalogOnly.PriceMismatches == nil || len(catalogOnly.PriceMismatches) != 0 {
		t.Fatalf("catalog-only mismatches = %#v, %v", catalogOnly.PriceMismatches, err)
	}
}

func TestSettingsViewCarriesCommunityStatusAndModels(t *testing.T) {
	status := CommunityStatus{Version: "litellm:0123456789ab", SHA256: "ab", Entries: 321, FetchedAt: projectionAt}
	models := []CommunityModelUsage{{Provider: "openai", Model: "gpt-6-sol", Count: 4}}
	view, err := BuildPricingSettingsView(mustEmbeddedCatalog(t), SettingsProjectionInput{At: projectionAt,
		CommunityStatus: status, CommunityModels: models})
	if err != nil {
		t.Fatal(err)
	}
	models[0].Count = 99
	if view.Community != status || len(view.CommunityModels) != 1 || view.CommunityModels[0].Count != 4 {
		t.Fatalf("view community = %#v / %#v", view.Community, view.CommunityModels)
	}
	root := ToUsagePricingSettingsView(view)
	if root.CommunityTable.FetchedAt == nil || root.CommunityTable.Entries != 321 || root.CommunityModels[0].Count != 4 {
		t.Fatalf("root view = %#v", root.CommunityTable)
	}
	bundledView := ToUsagePricingSettingsView(PricingSettingsView{Community: CommunityStatus{Bundled: true}})
	if bundledView.CommunityTable.FetchedAt != nil {
		t.Fatal("bundled copy must not report a fetch time")
	}
}
