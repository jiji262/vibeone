package runtime

import (
	"context"
	"slices"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

var aliasSupersedeCall = time.Date(2026, 9, 25, 10, 0, 0, 0, time.UTC)

// 旧精选表没有 claude-opus-5-5 时,用户配别名 claude-opus-5-5 -> claude-opus-5 让调用按 opus-5 定价。
// 新表收录 opus-5-5 后查价时官方条目优先,新调用按 $4 算;历史行必须一起重算,
// 否则同一个模型历史按 $5、新调用按 $4。同一快照下按原名 claude-opus-5 定价的行不动。
func TestRepriceStoredRepricesAliasPricedCallsOnceModelIsOfficial(t *testing.T) {
	aliases := map[string]string{"claude-opus-5-5": "claude-opus-5"}
	aliased := opusAttempt("attempt-alias", "claude-opus-5-5")
	native := opusAttempt("attempt-native", "claude-opus-5")
	store := frozenUnder(t, catalogWithoutOpus55(t), aliases, aliased, native)
	if store.attempts[0].PricingSnapshotID != store.attempts[1].PricingSnapshotID ||
		*store.attempts[0].CostMicroUSD != 5_000_000 {
		t.Fatalf("fixture not frozen through the alias: %#v", store.attempts)
	}
	adapter := mustRepricePricing(t, testCatalog(t))
	adapter.PublishModelAliases(aliases)
	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 1 || len(store.applied) != 1 || store.applied[0].ID != "attempt-alias" {
		t.Fatalf("reprice = %d/%v applied=%#v", count, err, store.applied)
	}
	if cost := store.applied[0].CostMicroUSD; cost == nil || *cost != 4_000_000 {
		t.Fatalf("alias-priced call kept the alias target's price: %#v", store.applied[0])
	}
	want := []usage.SnapshotModel{{SnapshotID: store.attempts[0].PricingSnapshotID, Model: "claude-opus-5-5"}}
	if selector := store.selectors[0]; !slices.Equal(selector.SnapshotModels, want) || len(selector.SnapshotIDs) != 0 {
		t.Fatalf("selector = %#v, want only the alias-priced model", selector)
	}
}

// 冻结它的就是当前这版表:当时已按同一规则查过价(官方条目若没被选上,是因为调用落在价格空档),
// 重算只会得到同样的结果,不能每次启动都把这些行重写一遍。
func TestSupersededAliasModelsSkipsSnapshotsFrozenByCurrentCatalog(t *testing.T) {
	aliases := map[string]string{"claude-opus-5-5": "claude-opus-5"}
	gapped := catalogWithOpus55Gap(t)
	store := frozenUnder(t, gapped, aliases, opusAttempt("attempt-alias", "claude-opus-5-5"))
	adapter := mustRepricePricing(t, gapped)
	adapter.PublishModelAliases(aliases)
	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 0 || len(store.selectors[0].SnapshotModels) != 0 {
		t.Fatalf("same-version snapshot was judged: %d/%v selectors=%#v", count, err, store.selectors)
	}
	// 对照:同一份快照遇到更新的表(内容相同、版本更新)照常选中。
	newer := gapped
	newer.Version = "2026-12-01"
	models := []usage.SnapshotModel{{SnapshotID: store.attempts[0].PricingSnapshotID, Model: "claude-opus-5-5"}}
	if got := supersededAliasModels(newer, store.referenced, models); !slices.Equal(got, models) {
		t.Fatalf("older snapshot must be judged: %#v", got)
	}
}

func catalogWithoutOpus55(t *testing.T) pricing.Catalog {
	t.Helper()
	catalog := testCatalog(t)
	catalog.Version = "2026-08-17"
	catalog.Entries = slices.DeleteFunc(slices.Clone(catalog.Entries), func(entry pricing.Entry) bool {
		return entry.CanonicalModel == "claude-opus-5-5"
	})
	return catalog
}

// catalogWithOpus55Gap 让 opus-5-5 的唯一条目在调用之前就已结束:调用落在价格空档,查价退回用户别名。
func catalogWithOpus55Gap(t *testing.T) pricing.Catalog {
	t.Helper()
	catalog := testCatalog(t)
	catalog.Entries = slices.Clone(catalog.Entries)
	ended := aliasSupersedeCall.Add(-24 * time.Hour)
	for index := range catalog.Entries {
		if catalog.Entries[index].CanonicalModel == "claude-opus-5-5" {
			catalog.Entries[index].EffectiveTo = &ended
		}
	}
	return catalog
}

func opusAttempt(id, model string) usage.NetworkAttempt {
	attempt := fableAttempt(id, aliasSupersedeCall)
	attempt.Model = model
	attempt.TokenUsage.OutputNonReasoning = usage.Int64(0)
	return attempt
}
