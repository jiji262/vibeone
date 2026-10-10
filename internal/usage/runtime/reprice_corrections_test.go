package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

var (
	correctionLaunch = time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC)
	correctionPromo  = time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
)

// 真机:旧精选表把 gpt-5.6-sol 记成 $5/$30 且不设终点,而官方自 2026-08-21 起已是 $4/$20。
// 新版把条目拆成两段后,08-21 之后按旧价冻结的调用必须重算;
// 08-21 之前的调用金额不变,只把快照换成新版。
func TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval(t *testing.T) {
	before := correctionSolAttempt("attempt-before", correctionPromo.Add(-24*time.Hour))
	after := correctionSolAttempt("attempt-after", correctionPromo.Add(24*time.Hour))
	store := frozenUnderStaleCatalog(t, before, after)
	stale := store.attempts[0].PricingSnapshotID
	count, err := mustRepricePricing(t, correctedSolCatalog()).RepriceStored(
		context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 2 {
		t.Fatalf("reprice = %d, %v", count, err)
	}
	costs := map[string]int64{}
	for _, attempt := range store.applied {
		if attempt.PricingSnapshotID == stale || !attempt.CostCovered || attempt.CostMicroUSD == nil {
			t.Fatalf("corrected attempt kept stale provenance: %#v", attempt)
		}
		costs[attempt.ID] = *attempt.CostMicroUSD
	}
	if costs["attempt-before"] != 5_000_000 || costs["attempt-after"] != 4_000_000 {
		t.Fatalf("corrected costs = %v", costs)
	}
	if len(store.snapshots) != 2 {
		t.Fatalf("new snapshots = %#v", store.snapshots)
	}
}

// 版本号变了但费率与区间原样:不选中任何已定价行,历史不动。
func TestRepriceStoredLeavesStillValidCatalogPricesAlone(t *testing.T) {
	store := frozenUnderStaleCatalog(t, correctionSolAttempt("attempt-1", correctionPromo.Add(24*time.Hour)))
	bumped := staleSolCatalog()
	bumped.Version = "2026-10-09"
	count, err := mustRepricePricing(t, bumped).RepriceStored(context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 0 || store.applied != nil || len(store.selectors[0].SnapshotIDs) != 0 {
		t.Fatalf("still-valid prices were repriced: %d/%v selectors=%#v", count, err, store.selectors)
	}
}

// 不开 Corrections 时只补未定价行,精选价算过的行一律不动。
func TestRepriceStoredWithoutCorrectionsKeepsCoveredRows(t *testing.T) {
	store := frozenUnderStaleCatalog(t, correctionSolAttempt("attempt-1", correctionPromo.Add(24*time.Hour)))
	count, err := mustRepricePricing(t, correctedSolCatalog()).RepriceStored(context.Background(), store, RepriceScope{})
	selector := store.selectors[0]
	if err != nil || count != 0 || store.applied != nil || !selector.Unpriced || len(selector.SnapshotIDs) != 0 {
		t.Fatalf("covered rows touched without corrections: %d/%v selector=%#v", count, err, selector)
	}
}

// 新表里算不出价(模型被删)时保留原价:拿不准就不覆盖,下次启动仍会被选中重试。
func TestRepriceStoredKeepsOldPriceWhenCorrectionCannotPrice(t *testing.T) {
	store := frozenUnderStaleCatalog(t, correctionSolAttempt("attempt-1", correctionPromo.Add(24*time.Hour)))
	empty := pricing.Catalog{Version: "2026-10-09"}
	count, err := mustRepricePricing(t, empty).RepriceStored(context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 0 || store.applied != nil {
		t.Fatalf("unpriceable correction overwrote the old price: %d/%v %#v", count, err, store.applied)
	}
	if len(store.selectors[0].SnapshotIDs) != 1 {
		t.Fatalf("removed model must still be selected: %#v", store.selectors)
	}
}

// 只判定精选表(YYYY-MM-DD 版本)冻结的快照;其它来源与解析不了的快照不在精选价修正的范围里。
func TestCorrectedSnapshotIDsOnlyJudgesCuratedSnapshots(t *testing.T) {
	entry := correctionSolEntry(correctionLaunch, nil, "5", "30")
	community, err := json.Marshal(publicSnapshotDocument{CatalogVersion: "litellm:0123456789ab", Entry: entry})
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []usage.PricingSnapshot{
		{ID: "sha256:community", CatalogJSON: string(community)},
		{ID: "sha256:garbled", CatalogJSON: `{"catalogVersion":`},
	}
	if ids := correctedSnapshotIDs(pricing.Catalog{Version: "2026-10-09"}, snapshots); len(ids) != 0 {
		t.Fatalf("non-curated snapshots were judged: %v", ids)
	}
}

func frozenUnderStaleCatalog(t *testing.T, attempts ...usage.NetworkAttempt) *repriceStoreStub {
	t.Helper()
	store := &repriceStoreStub{}
	snapshots := map[string]usage.PricingSnapshot{}
	for _, attempt := range attempts {
		snapshot, found, err := priceAttempt(pricing.Sources{Catalog: staleSolCatalog()}, nil, &attempt)
		if err != nil || !found || !attempt.CostCovered {
			t.Fatalf("freeze %s: found=%v err=%v attempt=%#v", attempt.ID, found, err, attempt)
		}
		store.attempts = append(store.attempts, attempt)
		snapshots[snapshot.ID] = snapshot
	}
	store.referenced = sortedPricingSnapshots(snapshots)
	return store
}

func staleSolCatalog() pricing.Catalog {
	return pricing.Catalog{Version: "2026-08-17", Entries: []pricing.Entry{
		correctionSolEntry(correctionLaunch, nil, "5", "30"),
	}}
}

func correctedSolCatalog() pricing.Catalog {
	promo := correctionPromo
	return pricing.Catalog{Version: "2026-10-09", Entries: []pricing.Entry{
		correctionSolEntry(correctionLaunch, &promo, "5", "30"),
		correctionSolEntry(correctionPromo, nil, "4", "20"),
	}}
}

func correctionSolEntry(from time.Time, to *time.Time, input, output string) pricing.Entry {
	read, write := "0.5", "6.25"
	return pricing.Entry{
		Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
		CanonicalModel: "gpt-5.6-sol", Family: "gpt-5.6", EffectiveFrom: from, EffectiveTo: to,
		Currency: "USD", Unit: "USD/MTok", ToolUnit: "USD/call",
		Rates:     pricing.Rates{Input: &input, CacheRead: &read, CacheWrite: &write, Output: &output},
		SourceURL: "https://developers.openai.com/api/docs/models/gpt-5.6-sol",
	}
}

func correctionSolAttempt(id string, at time.Time) usage.NetworkAttempt {
	return usage.NetworkAttempt{
		ID: id, Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol",
		StartedAt: at, EndedAt: at, TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(1_000_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite: usage.Int64(0), OutputNonReasoning: usage.Int64(0), OutputReasoning: usage.Int64(0),
		},
	}
}
