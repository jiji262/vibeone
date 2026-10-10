package runtime

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type repriceStoreStub struct {
	attempts   []usage.NetworkAttempt
	referenced []usage.PricingSnapshot
	selectors  []usage.RepriceSelector
	applied    []usage.NetworkAttempt
	snapshots  []usage.PricingSnapshot
	applyCalls int
}

func (stub *repriceStoreStub) ListRepriceCandidates(_ context.Context, selector usage.RepriceSelector,
	afterID string, limit int) ([]usage.NetworkAttempt, error) {
	if afterID == "" {
		stub.selectors = append(stub.selectors, selector)
	}
	page := make([]usage.NetworkAttempt, 0, limit)
	for _, attempt := range stub.attempts {
		if attempt.ID > afterID && stubSelects(selector, attempt) {
			page = append(page, attempt)
		}
		if len(page) == limit {
			break
		}
	}
	return page, nil
}

// stubSelects 与 store 的 repriceCondition 同一口径:未定价 / 指定价格来源 / 指定快照 / 指定 (快照, 模型名) 取并集。
func stubSelects(selector usage.RepriceSelector, attempt usage.NetworkAttempt) bool {
	unpriced := !attempt.CostCovered && attempt.CostMicroUSD == nil
	if slices.Contains(selector.SnapshotModels, usage.SnapshotModel{SnapshotID: attempt.PricingSnapshotID, Model: attempt.Model}) {
		return true
	}
	return selector.Unpriced && unpriced || slices.Contains(selector.SnapshotIDs, attempt.PricingSnapshotID) ||
		slices.Contains(selector.Sources, attempt.CostSource)
}

func (stub *repriceStoreStub) ListReferencedPricingSnapshots(context.Context) ([]usage.PricingSnapshot, error) {
	return stub.referenced, nil
}

func (stub *repriceStoreStub) ListPricedSnapshotModels(context.Context) ([]usage.SnapshotModel, error) {
	models := make([]usage.SnapshotModel, 0)
	for _, attempt := range stub.attempts {
		item := usage.SnapshotModel{SnapshotID: attempt.PricingSnapshotID, Model: attempt.Model}
		if attempt.CostCovered && item.SnapshotID != "" && !slices.Contains(models, item) {
			models = append(models, item)
		}
	}
	return models, nil
}

func (stub *repriceStoreStub) ApplyRepricedAttempts(_ context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error) {
	stub.applyCalls++
	stub.applied = append(stub.applied, attempts...)
	stub.snapshots = append(stub.snapshots, snapshots...)
	return len(attempts), nil
}

// 真机事故形态:历史 anthropic attempts 因 OutputReasoning/未分类缓存写为 nil
// 被判 canonical_usage_unknown。引擎修复后,启动补价必须能把它们追成精确价;
// 仍算不出价的(目录没有的模型)保持原状不写回。
func TestRepriceStoredBackfillsClaudeShapedHistory(t *testing.T) {
	adapter := mustRepricePricing(t, fableCatalogFrom(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	claudeShaped := fableAttempt("attempt-1", at)
	claudeShaped.CostUnknownReason = "canonical_usage_unknown"
	unknownModel := fableAttempt("attempt-2", at)
	unknownModel.Model = "claude-mystery"
	store := &repriceStoreStub{attempts: []usage.NetworkAttempt{claudeShaped, unknownModel}}

	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || len(store.applied) != 1 || store.applied[0].ID != "attempt-1" {
		t.Fatalf("repriced = %d, applied = %#v", count, store.applied)
	}
	repriced := store.applied[0]
	// 10 + 5 = 15 USD
	if repriced.CostMicroUSD == nil || *repriced.CostMicroUSD != 15_000_000 || !repriced.CostCovered {
		t.Fatalf("repriced cost = %#v", repriced)
	}
	if repriced.CostUnknownReason != "" || repriced.PricingSnapshotID == "" {
		t.Fatalf("repriced provenance = %#v", repriced)
	}
	if len(store.snapshots) != 1 || !strings.HasPrefix(store.snapshots[0].ID, "sha256:") {
		t.Fatalf("snapshots = %#v", store.snapshots)
	}
}

// 一页都定不出价时不应发起任何写入。
func TestRepriceStoredSkipsApplyWhenNothingPrices(t *testing.T) {
	adapter := mustRepricePricing(t, pricing.Catalog{Version: "empty"})
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	store := &repriceStoreStub{attempts: []usage.NetworkAttempt{{
		ID: "attempt-1", Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		StartedAt: at, EndedAt: at,
	}}}
	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil || count != 0 || store.applied != nil {
		t.Fatalf("empty catalog reprice = %d/%v applied=%#v", count, err, store.applied)
	}
}

// 早于目录起始日的历史调用按最早已知价外推后,ResolveModel(建快照)与 Estimate
// (写 pricing_snapshot_id)必须落在同一条目上。两边不一致会写出指向空快照的
// 外键(network_attempts.pricing_snapshot_id REFERENCES pricing_snapshots(id))。
func TestRepriceStoredExtrapolatesBeforeCatalogStartWithMatchingSnapshot(t *testing.T) {
	adapter := mustRepricePricing(t, fableCatalogFrom(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)))
	attempt := fableAttempt("attempt-1", time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))
	attempt.CostUnknownReason = "model_unpriced"
	store := &repriceStoreStub{attempts: []usage.NetworkAttempt{attempt}}

	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil || count != 1 {
		t.Fatalf("reprice = %d/%v", count, err)
	}
	repriced := store.applied[0]
	// 与生效期内同一条目同价:10 + 5 = 15 USD。
	if !repriced.CostCovered || repriced.CostMicroUSD == nil || *repriced.CostMicroUSD != 15_000_000 {
		t.Fatalf("extrapolated cost = %#v", repriced)
	}
	if repriced.CostFormula != "extrapolated_earliest+base" || repriced.CostUnknownReason != "" {
		t.Fatalf("extrapolation not disclosed: %#v", repriced)
	}
	if len(store.snapshots) != 1 || store.snapshots[0].ID != repriced.PricingSnapshotID {
		t.Fatalf("snapshot %#v does not back attempt %q", store.snapshots, repriced.PricingSnapshotID)
	}
}

// 补价逐页提交:跨页时每页各写一次,不把全部结果攒到内存里最后一次写。
func TestRepriceStoredAppliesEachPageSeparately(t *testing.T) {
	adapter := mustRepricePricing(t, fableCatalogFrom(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	store := &repriceStoreStub{}
	for index := 0; index <= repriceListPageSize; index++ {
		store.attempts = append(store.attempts, fableAttempt(fmt.Sprintf("attempt-%05d", index), at))
	}
	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil || count != repriceListPageSize+1 || store.applyCalls != 2 {
		t.Fatalf("reprice = %d/%v, apply calls = %d", count, err, store.applyCalls)
	}
}

func mustRepricePricing(t *testing.T, catalog pricing.Catalog) *Pricing {
	t.Helper()
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func fableAttempt(id string, at time.Time) usage.NetworkAttempt {
	return usage.NetworkAttempt{
		ID: id, Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		StartedAt: at, EndedAt: at, TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(1_000_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite5m: usage.Int64(0), InputCacheWrite1h: usage.Int64(0),
			OutputNonReasoning: usage.Int64(100_000),
		},
	}
}

func fableCatalogFrom(effectiveFrom time.Time) pricing.Catalog {
	read, write5m, write1h, input, output := "1", "12.5", "20", "10", "50"
	return pricing.Catalog{Version: "reprice-v1", Entries: []pricing.Entry{{
		Provider: "anthropic", BillingSurface: "api", CanonicalModel: "claude-fable-5",
		EffectiveFrom: effectiveFrom, Currency: "USD",
		Unit: "USD/MTok", Rates: pricing.Rates{Input: &input, CacheRead: &read,
			CacheWrite5m: &write5m, CacheWrite1h: &write1h, Output: &output},
		SourceURL: "https://platform.claude.com/docs/en/about-claude/pricing",
	}}}
}
