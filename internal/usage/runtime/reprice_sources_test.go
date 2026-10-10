package runtime

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 经 Batch 1 的 repriceStoreStub:按来源选行必须落在 RepriceSelector.Sources 上。不开 Community
// 时社区价行不进范围;开了以后表没变的行不写回,表变价的行才写回,来源仍是社区价。
func TestRepriceStoredSelectsCommunityRowsBySource(t *testing.T) {
	ctx := context.Background()
	community := string(pricing.CostSourceCommunity)
	runtime := &sourcesRuntimeStub{catalog: pricing.Catalog{Version: curatedVersionAfter},
		community: communityFixtureTable(t, "community-model", 3e-06)}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	attempt := pricedIngestBatch("community-model").Attempts[0]
	sources := pricing.Sources{Catalog: runtime.catalog, Community: runtime.community}
	if _, found, err := priceAttempt(sources, nil, &attempt); err != nil || !found || attempt.CostSource != community {
		t.Fatalf("freeze community fixture: found=%v err=%v attempt=%#v", found, err, attempt)
	}
	repo := &repriceStoreStub{attempts: []usage.NetworkAttempt{attempt}}
	if count, err := adapter.RepriceStored(ctx, repo, RepriceScope{}); err != nil || count != 0 ||
		len(repo.selectors[0].Sources) != 0 {
		t.Fatalf("plain scope = %d/%v selector=%#v", count, err, repo.selectors[0])
	}
	if count, err := adapter.RepriceStored(ctx, repo, RepriceScope{Community: true}); err != nil || count != 0 ||
		!slices.Equal(repo.selectors[1].Sources, []string{community}) {
		t.Fatalf("unchanged table rewrote %d rows (%v) selector=%#v", count, err, repo.selectors[1])
	}
	runtime.community = communityFixtureTable(t, "community-model", 5e-06)
	count, err := adapter.RepriceStored(ctx, repo, RepriceScope{Community: true})
	if err != nil || count != 1 || *repo.applied[0].CostMicroUSD != 5_000_000 || repo.applied[0].CostSource != community {
		t.Fatalf("refreshed community row = %d/%v applied=%#v", count, err, repo.applied)
	}
}

// 社区价行在启动重算里:精选表后来认识了这个模型就改按精选价;两张表都不认识了就保留旧价。
func TestRepriceStoredCommunityRowsFollowCuratedOrKeepOldPrice(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	seedCommunityPricedAttempt(t, db, communitySeed{id: "known", model: "official-model", cost: 777})
	seedCommunityPricedAttempt(t, db, communitySeed{id: "vanished", model: "vanished-model", cost: 333})
	adapter, err := NewPricing(&sourcesRuntimeStub{catalog: pricedIngestCatalog("1")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.RepriceStored(ctx, db, RepriceScope{Community: true}); err != nil {
		t.Fatal(err)
	}
	known := storedAttempt(t, db, "known")
	if known.CostSource != string(pricing.CostSourceCatalog) || *known.CostMicroUSD != 1_000_000 {
		t.Fatalf("curated takeover = %q/%d", known.CostSource, *known.CostMicroUSD)
	}
	vanished := storedAttempt(t, db, "vanished")
	if vanished.CostSource != string(pricing.CostSourceCommunity) || *vanished.CostMicroUSD != 333 {
		t.Fatalf("vanished community model = %q/%d, want litellm/333", vanished.CostSource, *vanished.CostMicroUSD)
	}
}

// 社区表内容变化后,按社区价冻结的调用改按新表重算,来源与规则前缀保持社区价口径。
func TestRepriceStoredRefreshesCommunityPricedRows(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: pricedIngestCatalog("1"),
		community: communityFixtureTable(t, "community-model", 3e-06)}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ingest, err := NewPricedIngest(db, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.Ingest(ctx, pricedIngestBatch("community-model")); err != nil {
		t.Fatal(err)
	}
	first := storedAttempt(t, db, "priced")
	if first.CostSource != string(pricing.CostSourceCommunity) || *first.CostMicroUSD != 3_000_000 ||
		!strings.HasPrefix(first.CostFormula, pricing.CommunityRulePrefix) {
		t.Fatalf("community ingest = %q/%d/%q", first.CostSource, *first.CostMicroUSD, first.CostFormula)
	}
	runtime.community = communityFixtureTable(t, "community-model", 5e-06)
	if _, err := adapter.RepriceStored(ctx, db, RepriceScope{Community: true}); err != nil {
		t.Fatal(err)
	}
	after := storedAttempt(t, db, "priced")
	if after.CostSource != string(pricing.CostSourceCommunity) || *after.CostMicroUSD != 5_000_000 {
		t.Fatalf("community refresh = %q/%d, want litellm/5000000", after.CostSource, *after.CostMicroUSD)
	}
}

// 精选表正常调价:旧条目截止、新条目从切换日起生效。调用时刻适用的费率没变,金额与来源都不动;
// 升级判定会把旧快照(开区间条目)列进待查范围,这一行换到新快照上一次,之后不再被选中、不再改写。
func TestRepriceStoredKeepsAmountOnNormalCuratedPriceChange(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: curatedFixtureCatalog("1", curatedVersionBefore)}
	adapter := ingestPricedFixture(t, db, runtime)
	runtime.catalog = scheduledPriceChangeCatalog(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), "3")
	scope := RepriceScope{Corrections: true, Community: true}
	first, err := adapter.RepriceStored(ctx, db, scope)
	if err != nil || first != 1 {
		t.Fatalf("first reprice = %d, %v; want the open-ended snapshot moved once", first, err)
	}
	after := storedAttempt(t, db, "priced")
	if *after.CostMicroUSD != 1_000_000 || after.CostSource != string(pricing.CostSourceCatalog) {
		t.Fatalf("amount rewritten: %d/%q, want 1000000/catalog", *after.CostMicroUSD, after.CostSource)
	}
	if again, err := adapter.RepriceStored(ctx, db, scope); err != nil || again != 0 {
		t.Fatalf("second reprice = %d, %v; converged rows must not be rewritten on every startup", again, err)
	}
}

// 精选表对同一时段改了费率(数据修正):旧快照不再适用,调用按新费率重算,来源仍是精选价。
func TestRepriceStoredAppliesCuratedCorrection(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: curatedFixtureCatalog("1", curatedVersionBefore)}
	adapter := ingestPricedFixture(t, db, runtime)
	runtime.catalog = curatedFixtureCatalog("1.5", curatedVersionAfter)
	if _, err := adapter.RepriceStored(ctx, db, RepriceScope{Corrections: true}); err != nil {
		t.Fatal(err)
	}
	after := storedAttempt(t, db, "priced")
	if *after.CostMicroUSD != 1_500_000 || after.CostSource != string(pricing.CostSourceCatalog) {
		t.Fatalf("corrected attempt = %d/%q, want 1500000/catalog", *after.CostMicroUSD, after.CostSource)
	}
}
