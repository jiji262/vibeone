package runtime

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 已安装的更新表读不了时 CurrentCatalog 回退到较旧的内置表。更新表冻结的快照在旧表里对不上,
// 也不能被当成「精选价被修正」改回旧价;否则历史费用随文件能否读取来回摆。
func TestRepriceStoredKeepsPricesFrozenByNewerCatalog(t *testing.T) {
	newer := pricing.Catalog{Version: "2026-11-15", Entries: []pricing.Entry{
		correctionSolEntry(correctionLaunch, nil, "3", "15"),
	}}
	store := frozenUnder(t, newer, nil, correctionSolAttempt("attempt-1", correctionPromo.Add(24*time.Hour)))
	count, err := mustRepricePricing(t, correctedSolCatalog()).RepriceStored(
		context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 0 || store.applied != nil || len(store.selectors[0].SnapshotIDs) != 0 {
		t.Fatalf("newer catalog price overwritten by older catalog: %d/%v selectors=%#v", count, err, store.selectors)
	}
	// 对照:同一份快照遇到比它新的表,费率对不上照常重算,说明上面没被选中只因为冻结它的表更新。
	current := correctedSolCatalog()
	current.Version = "2026-12-01"
	if ids := correctedSnapshotIDs(current, store.referenced); len(ids) != 1 {
		t.Fatalf("same-version catalog with different rates must still correct: %v", ids)
	}
}

// frozenUnder 按给定精选表与别名走摄入定价路径冻结价格,返回装着这些行与所引用快照的桩。
func frozenUnder(t *testing.T, catalog pricing.Catalog, aliases map[string]string,
	attempts ...usage.NetworkAttempt) *repriceStoreStub {
	t.Helper()
	adapter := mustRepricePricing(t, catalog)
	adapter.PublishModelAliases(aliases)
	batch, err := adapter.priceIngestBatch(context.Background(), usage.IngestBatch{Attempts: attempts})
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range batch.Attempts {
		if !attempt.CostCovered || attempt.PricingSnapshotID == "" {
			t.Fatalf("freeze %s under %s: %#v", attempt.ID, catalog.Version, attempt)
		}
	}
	return &repriceStoreStub{attempts: batch.Attempts, referenced: batch.PricingSnapshots}
}
