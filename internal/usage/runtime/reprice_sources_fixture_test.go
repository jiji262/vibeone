package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

const (
	// communityOutputRatio 只用于造社区表夹具:输出单价 = 输入单价 × 4。
	communityOutputRatio = 4
	// curatedVersionBefore / curatedVersionAfter 是精选表格式(YYYY-MM-DD)的版本号:
	// Batch 1 的 correctedSnapshotIDs 只判定这种版本冻结的快照,catalog-v1 一类会被整体跳过。
	curatedVersionBefore = "2026-08-17"
	curatedVersionAfter  = "2026-10-09"
)

// sourcesRuntimeStub 同时提供精选表与社区表;测试中途改字段即模拟表更新。
type sourcesRuntimeStub struct {
	catalog   pricing.Catalog
	community *pricing.CommunityTable
}

func (stub *sourcesRuntimeStub) CurrentCatalog(context.Context) (pricing.Catalog, error) {
	return stub.catalog, nil
}

func (stub *sourcesRuntimeStub) CurrentCommunity(context.Context) (*pricing.CommunityTable, error) {
	return stub.community, nil
}

func (stub *sourcesRuntimeStub) CommunityStatus(context.Context) (pricing.CommunityStatus, error) {
	return pricing.CommunityStatus{}, nil
}

func (stub *sourcesRuntimeStub) Check(context.Context, pricing.CheckInput) (pricing.UpdateResult, error) {
	return pricing.UpdateResult{}, nil
}

func openRepriceStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	return db
}

// curatedFixtureCatalog 是带精选表版本号的 pricedIngestCatalog(official-model,输入 inputRate USD/MTok)。
func curatedFixtureCatalog(inputRate, version string) pricing.Catalog {
	catalog := pricedIngestCatalog(inputRate)
	catalog.Version = version
	return catalog
}

// ingestPricedFixture 经摄入定价落一条 official-model 调用(request-priced)。
func ingestPricedFixture(t *testing.T, db *store.Store, runtime *sourcesRuntimeStub) *Pricing {
	t.Helper()
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ingest, err := NewPricedIngest(db, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.Ingest(context.Background(), pricedIngestBatch("official-model")); err != nil {
		t.Fatal(err)
	}
	return adapter
}

type communitySeed struct {
	id, model string
	cost      int64
}

// seedCommunityPricedAttempt 直接落一条「按社区价冻结」的调用,绕开摄入定价。
func seedCommunityPricedAttempt(t *testing.T, db *store.Store, seed communitySeed) {
	t.Helper()
	batch := pricedIngestBatch(seed.model)
	batch.Sessions = nil
	batch.Requests[0].ID, batch.Requests[0].SessionID = "request-"+seed.id, ""
	attempt := &batch.Attempts[0]
	attempt.ID, attempt.RequestID = "attempt-"+seed.id, "request-"+seed.id
	attempt.CostMicroUSD, attempt.CostCovered = usage.Int64(seed.cost), true
	attempt.CostFormula, attempt.CostSource = "litellm+base", string(pricing.CostSourceCommunity)
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func storedAttempt(t *testing.T, db *store.Store, id string) usage.NetworkAttempt {
	t.Helper()
	detail, err := db.GetRequest(context.Background(), "request-"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Attempts) != 1 || detail.Attempts[0].CostMicroUSD == nil {
		t.Fatalf("stored attempts for %s = %#v", id, detail.Attempts)
	}
	return detail.Attempts[0]
}

// scheduledPriceChangeCatalog 把 official-model 的单条目拆成「切换日前原价 / 之后 laterRate」两段。
func scheduledPriceChangeCatalog(cutover time.Time, laterRate string) pricing.Catalog {
	catalog := curatedFixtureCatalog("1", curatedVersionAfter)
	earlier := catalog.Entries[0]
	earlier.EffectiveTo = &cutover
	later := catalog.Entries[0]
	later.EffectiveFrom = cutover
	later.Rates.Input = &laterRate
	catalog.Entries = []pricing.Entry{earlier, later}
	return catalog
}

// communityFixtureTable 造一张只有一条 openai chat 模型的 LiteLLM 原版格式社区表(每 token 美元价)。
// ParseCommunityTable 不查条目下限(那是 ValidateCommunityReport 的事),单条即可。
func communityFixtureTable(t *testing.T, model string, inputPerToken float64) *pricing.CommunityTable {
	t.Helper()
	payload, err := json.Marshal(map[string]any{model: map[string]any{
		"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": inputPerToken,
		"output_cost_per_token": inputPerToken * communityOutputRatio,
	}})
	if err != nil {
		t.Fatal(err)
	}
	table, report, err := pricing.ParseCommunityTable(payload)
	if err != nil || report.Usable != 1 {
		t.Fatalf("community fixture report=%+v err=%v", report, err)
	}
	return &table
}
