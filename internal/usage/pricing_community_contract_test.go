package usage

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSettingsPricingAcceptsCommunityFields(t *testing.T) {
	fixture := `{"pricing":{
		"communityTable":{"sha256":"ab","fetchedAt":"2026-10-09T16:00:00+08:00","entries":321,"autoUpdate":true},
		"communityModels":[{"provider":"openai","model":"gpt-6-sol","count":4}],
		"priceMismatches":[{"provider":"openai","model":"gpt-5.6-sol","catalogRates":{"input":"5"},"communityRates":{"input":"4"}}],
		"unknownModels":[{"provider":"openai","model":"codex-auto-review","count":7,"reason":"no_public_price"}]}}`
	var settings Settings
	if err := json.Unmarshal([]byte(fixture), &settings); err != nil {
		t.Fatal(err)
	}
	table := settings.Pricing.CommunityTable
	if table.FetchedAt == nil || table.FetchedAt.Location() != time.UTC || table.Entries != 321 || !table.AutoUpdate {
		t.Fatalf("community table = %#v", table)
	}
	if unknown := settings.Pricing.UnknownModels[0]; unknown.Count != 7 || unknown.Reason != "no_public_price" {
		t.Fatalf("unknown model = %#v", unknown)
	}
	if rates := settings.Pricing.PriceMismatches[0].CommunityRates; rates.Input == nil || *rates.Input != "4" {
		t.Fatalf("mismatch rates = %#v", rates)
	}
}

// count 不加 omitempty:为 0 时也写出,前端绑定才有确定的默认值。
func TestUnknownModelAlwaysEncodesCount(t *testing.T) {
	encoded, err := json.Marshal(UnknownModel{Model: "m"})
	if err != nil || string(encoded) != `{"model":"m","count":0}` {
		t.Fatalf("unknown model JSON = %s, %v", encoded, err)
	}
}

func TestSettingsPricingRejectsUnknownCommunityFields(t *testing.T) {
	for _, fixture := range []string{
		`{"pricing":{"communityTable":{"etag":"x"}}}`,
		`{"pricing":{"communityModels":[{"model":"m","cost":1}]}}`,
		`{"pricing":{"priceMismatches":[{"model":"m","catalogRates":{"fast":"1"}}]}}`,
		`{"pricing":{"unknownModels":[{"model":"m","why":"x"}]}}`,
	} {
		var settings Settings
		if err := json.Unmarshal([]byte(fixture), &settings); err == nil {
			t.Fatalf("unknown community field accepted: %s", fixture)
		}
	}
}

func TestCloneCommunityPricingDetaches(t *testing.T) {
	fetched, input := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC), "4"
	view := PricingSettingsView{CommunityTable: CommunityTableStatus{FetchedAt: &fetched},
		CommunityModels: []CommunityModelUsage{{Model: "gpt-6-sol", Count: 1}},
		PriceMismatches: []PriceMismatch{{Model: "gpt-5.6-sol", CommunityRates: PriceRates{Input: &input}}}}
	clone := view
	CloneCommunityPricing(&clone)
	*clone.CommunityTable.FetchedAt = fetched.Add(time.Hour)
	clone.CommunityModels[0].Count = 9
	*clone.PriceMismatches[0].CommunityRates.Input = "9"
	if !view.CommunityTable.FetchedAt.Equal(fetched) || view.CommunityModels[0].Count != 1 || input != "4" {
		t.Fatal("CloneCommunityPricing left shared state")
	}
}
