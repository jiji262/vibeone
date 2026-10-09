package runtime

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

const communityRuntimeTable = `{
	"community-model": {"litellm_provider": "openai", "mode": "chat",
		"input_cost_per_token": 3e-06, "output_cost_per_token": 1.2e-05},
	"official-model": {"litellm_provider": "openai", "mode": "chat",
		"input_cost_per_token": 9e-06, "output_cost_per_token": 9e-06}
}`

func communityTableForTest(t *testing.T) *pricing.CommunityTable {
	t.Helper()
	table, report, err := pricing.ParseCommunityTable([]byte(communityRuntimeTable))
	if err != nil || report.Usable != 2 {
		t.Fatalf("community fixture report=%+v err=%v", report, err)
	}
	return &table
}

func communityPricing(t *testing.T) *Pricing {
	t.Helper()
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: pricedIngestCatalog("1"),
		community: communityTableForTest(t)})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

// 真实 store 入库:社区价快照必须通过 usage 的快照校验与外键,冻结价按 $3/MTok。
func TestPricedIngestFreezesCommunityPriceWithStoredSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	ingest, err := NewPricedIngest(db, communityPricing(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.Ingest(ctx, pricedIngestBatch("community-model")); err != nil {
		t.Fatal(err)
	}
	detail, err := db.GetRequest(ctx, "request-priced", nil)
	if err != nil {
		t.Fatal(err)
	}
	attempt := detail.Attempts[0]
	if !attempt.CostCovered || attempt.CostMicroUSD == nil || *attempt.CostMicroUSD != 3_000_000 ||
		attempt.CostFormula != pricing.CommunityRulePrefix+"base" || attempt.PricingSnapshotID == "" {
		t.Fatalf("community attempt = %#v", attempt)
	}
}

func TestPricedIngestPrefersCuratedAndVersionsCommunitySnapshots(t *testing.T) {
	cases := []struct{ model, formula, version string }{
		{"official-model", "base", `"catalogVersion":"catalog-v1"`},
		{"community-model", "litellm+base", `"catalogVersion":"litellm:`},
	}
	for _, test := range cases {
		sink := &pricedIngestSink{}
		ingest, err := NewPricedIngest(sink, communityPricing(t))
		if err != nil {
			t.Fatal(err)
		}
		if err := ingest.Ingest(context.Background(), pricedIngestBatch(test.model)); err != nil {
			t.Fatal(err)
		}
		attempt := sink.batch.Attempts[0]
		if attempt.CostFormula != test.formula || len(sink.batch.PricingSnapshots) != 1 ||
			!strings.Contains(sink.batch.PricingSnapshots[0].CatalogJSON, test.version) {
			t.Fatalf("%s: attempt=%#v snapshots=%#v", test.model, attempt, sink.batch.PricingSnapshots)
		}
	}
}

func TestCurrentProjectionAndUnknownQueueUseCommunityPrice(t *testing.T) {
	ctx := context.Background()
	adapter := communityPricing(t)
	attempt := pricedIngestBatch("community-model").Attempts[0]
	cost, covered, err := adapter.ProjectAttempt(ctx, attempt)
	if err != nil || !covered || cost == nil || *cost != 3_000_000 {
		t.Fatalf("ProjectAttempt cost=%v covered=%v err=%v", cost, covered, err)
	}
	prepared, err := adapter.PrepareCurrent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cost, covered, err := prepared.ProjectAttempt(ctx, attempt); err != nil || !covered || *cost != 3_000_000 {
		t.Fatalf("prepared cost=%v covered=%v err=%v", cost, covered, err)
	}
	view, err := adapter.Project(ctx, pricing.SettingsProjectionInput{
		At: time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC), UnknownModels: []pricing.UnknownModel{
			{Provider: "openai", BillingSurface: "api", Model: "community-model", Count: 3},
			{Provider: "openai", BillingSurface: "api", Model: "mystery-model", Count: 1},
		}})
	if err != nil || len(view.UnknownQueue) != 1 || view.UnknownQueue[0].Model != "mystery-model" {
		t.Fatalf("unknown queue = %#v err=%v", view.UnknownQueue, err)
	}
}

// 补价与摄入同一入口:未定价的历史行在社区表就绪后按社区价补上,快照版本是 litellm:<sha>。
// 守护 reprice.go 的 repricePage 真的带着社区表,而不是只剩精选表。
func TestRepriceStoredPricesUnpricedRowsFromCommunityTable(t *testing.T) {
	attempt := pricedIngestBatch("community-model").Attempts[0]
	attempt.CostUnknownReason = "model_unpriced"
	repo := &repriceStoreStub{attempts: []usage.NetworkAttempt{attempt}}
	count, err := communityPricing(t).RepriceStored(context.Background(), repo, RepriceScope{})
	if err != nil || count != 1 || len(repo.applied) != 1 {
		t.Fatalf("reprice = %d, %v, applied=%#v", count, err, repo.applied)
	}
	repriced := repo.applied[0]
	if repriced.CostMicroUSD == nil || *repriced.CostMicroUSD != 3_000_000 ||
		repriced.CostFormula != pricing.CommunityRulePrefix+"base" || len(repo.snapshots) != 1 ||
		repo.snapshots[0].ID != repriced.PricingSnapshotID ||
		!strings.Contains(repo.snapshots[0].CatalogJSON, `"catalogVersion":"litellm:`) {
		t.Fatalf("repriced=%#v snapshots=%#v", repriced, repo.snapshots)
	}
}
