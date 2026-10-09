package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"cursor/internal/usage/pricing"
)

// 社区价快照 ID 带整份原表的 sha256,上游几乎每天都在改与本机无关的条目。
// 只改了无关条目时,按社区价冻结的行金额与口径都不变,不能为换快照而写回、重建桶。
func TestRepriceStoredKeepsCommunityRowsWhenOnlyUnrelatedEntriesChange(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: pricedIngestCatalog("1"),
		community: communityPairTable(t, 3e-06, 1e-06)}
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
	before := storedAttempt(t, db, "priced")
	runtime.community = communityPairTable(t, 3e-06, 2e-06)
	count, err := adapter.RepriceStored(ctx, db, RepriceScope{Community: true})
	if err != nil || count != 0 {
		t.Fatalf("unrelated community change rewrote %d rows (%v)", count, err)
	}
	after := storedAttempt(t, db, "priced")
	if after.PricingSnapshotID != before.PricingSnapshotID || *after.CostMicroUSD != *before.CostMicroUSD {
		t.Fatalf("community row changed: %s/%d -> %s/%d", before.PricingSnapshotID, *before.CostMicroUSD,
			after.PricingSnapshotID, *after.CostMicroUSD)
	}
}

// communityPairTable 造一张两条 openai chat 模型的社区表:community-model 与无关的 other-model。
func communityPairTable(t *testing.T, modelInput, otherInput float64) *pricing.CommunityTable {
	t.Helper()
	entry := func(input float64) map[string]any {
		return map[string]any{"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": input, "output_cost_per_token": input * communityOutputRatio}
	}
	payload, err := json.Marshal(map[string]any{"community-model": entry(modelInput), "other-model": entry(otherInput)})
	if err != nil {
		t.Fatal(err)
	}
	table, report, err := pricing.ParseCommunityTable(payload)
	if err != nil || report.Usable != 2 {
		t.Fatalf("community pair report=%+v err=%v", report, err)
	}
	return &table
}
