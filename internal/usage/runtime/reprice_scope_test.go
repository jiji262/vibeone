package runtime

import (
	"context"
	"slices"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func TestRepriceSelectorForScope(t *testing.T) {
	community := string(pricing.CostSourceCommunity)
	if startup := repriceSelectorFor(RepriceScope{Community: true}); !startup.Unpriced ||
		!slices.Equal(startup.Sources, []string{community}) {
		t.Fatalf("community selector = %#v", startup)
	}
	if plain := repriceSelectorFor(RepriceScope{Corrections: true}); !plain.Unpriced || len(plain.Sources) != 0 {
		t.Fatalf("unpriced-only selector = %#v", plain)
	}
}

// 装上新精选表后的补价(Corrections+Community)要同时带上社区价行与 Batch 1 的两类修正范围。
// 照旧写法把 repriceSelector 整段换掉,经别名定价、模型已被收录的历史行就再也选不中。
func TestRepriceSelectorKeepsCorrectionRangesWithCommunity(t *testing.T) {
	aliases := map[string]string{"claude-opus-5-5": "claude-opus-5"}
	store := frozenUnder(t, catalogWithoutOpus55(t), aliases, opusAttempt("attempt-alias", "claude-opus-5-5"))
	adapter := mustRepricePricing(t, testCatalog(t))
	adapter.PublishModelAliases(aliases)
	scope := RepriceScope{Corrections: true, Community: true}
	if _, err := adapter.RepriceStored(context.Background(), store, scope); err != nil {
		t.Fatal(err)
	}
	selector := store.selectors[0]
	want := []usage.SnapshotModel{{SnapshotID: store.attempts[0].PricingSnapshotID, Model: "claude-opus-5-5"}}
	if !selector.Unpriced || !slices.Equal(selector.Sources, []string{string(pricing.CostSourceCommunity)}) ||
		!slices.Equal(selector.SnapshotModels, want) {
		t.Fatalf("catalog upgrade selector = %#v", selector)
	}
}

func TestRepriceKeepsOnlyChangedPricedResults(t *testing.T) {
	priced := func(cost int64, formula, source string) usage.NetworkAttempt {
		return usage.NetworkAttempt{CostMicroUSD: usage.Int64(cost), CostCovered: true,
			CostFormula: formula, CostSource: source, PricingSnapshotID: "sha256:" + source + "/" + formula}
	}
	community, catalog := string(pricing.CostSourceCommunity), string(pricing.CostSourceCatalog)
	resnapshotted := priced(5, "base", catalog)
	resnapshotted.PricingSnapshotID = "sha256:next-catalog"
	republished := priced(5, "litellm+base", community)
	republished.PricingSnapshotID = "sha256:next-community-table"
	sourceOnly := priced(5, "base", community)
	sourceOnly.PricingSnapshotID = "sha256:" + catalog + "/base"
	formulaOnly := priced(5, "litellm+long_context", community)
	formulaOnly.PricingSnapshotID = republished.PricingSnapshotID
	cases := []struct {
		name               string
		original, repriced usage.NetworkAttempt
		want               bool
	}{
		{"newly priced", usage.NetworkAttempt{}, priced(5, "base", catalog), true},
		{"still unpriced", usage.NetworkAttempt{}, usage.NetworkAttempt{CostUnknownReason: "model_unpriced"}, false},
		{"community model gone", priced(5, "litellm+base", community), usage.NetworkAttempt{}, false},
		{"nothing changed", priced(5, "base", catalog), priced(5, "base", catalog), false},
		{"same price new snapshot", priced(5, "base", catalog), resnapshotted, true},
		{"price corrected", priced(5, "base", catalog), priced(4, "base", catalog), true},
		{"curated takes over", priced(5, "litellm+base", community), priced(5, "base", catalog), true},
		{"community table republished", priced(5, "litellm+base", community), republished, false},
		{"community price changed", priced(5, "litellm+base", community), priced(6, "litellm+base", community), true},
		{"source changes only", sourceOnly, priced(5, "base", catalog), true},
		{"community formula changes only", priced(5, "litellm+base", community), formulaOnly, true},
	}
	for _, item := range cases {
		if got := repriceKeeps(item.original, item.repriced); got != item.want {
			t.Fatalf("%s: keeps = %v, want %v", item.name, got, item.want)
		}
	}
}
