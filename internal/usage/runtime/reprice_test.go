package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type repriceStoreStub struct {
	unpriced  []usage.NetworkAttempt
	applied   []usage.NetworkAttempt
	snapshots []usage.PricingSnapshot
}

func (stub *repriceStoreStub) ListUnpricedAttempts(_ context.Context, afterID string, limit int) ([]usage.NetworkAttempt, error) {
	page := make([]usage.NetworkAttempt, 0, limit)
	for _, attempt := range stub.unpriced {
		if attempt.ID > afterID {
			page = append(page, attempt)
		}
		if len(page) == limit {
			break
		}
	}
	return page, nil
}

func (stub *repriceStoreStub) ApplyRepricedAttempts(_ context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error) {
	stub.applied = attempts
	stub.snapshots = snapshots
	return len(attempts), nil
}

// 真机事故形态:历史 anthropic attempts 因 OutputReasoning/未分类缓存写为 nil
// 被判 canonical_usage_unknown。引擎修复后,启动补价必须能把它们追成精确价;
// 仍算不出价的(目录没有的模型)保持原状不写回。
func TestRepriceStoredBackfillsClaudeShapedHistory(t *testing.T) {
	catalog := fableCatalogFrom(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	claudeShaped := usage.NetworkAttempt{
		ID: "attempt-1", Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		StartedAt: at, EndedAt: at, TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(1_000_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite5m: usage.Int64(0), InputCacheWrite1h: usage.Int64(0),
			OutputNonReasoning: usage.Int64(100_000),
		},
		CostUnknownReason: "canonical_usage_unknown",
	}
	unknownModel := usage.NetworkAttempt{
		ID: "attempt-2", Provider: "anthropic", BillingSurface: "api", Model: "claude-mystery",
		StartedAt: at, EndedAt: at, TokenUsage: claudeShaped.TokenUsage,
	}
	store := &repriceStoreStub{unpriced: []usage.NetworkAttempt{claudeShaped, unknownModel}}

	count, err := adapter.RepriceStored(context.Background(), store)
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
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: pricing.Catalog{Version: "empty"}})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	store := &repriceStoreStub{unpriced: []usage.NetworkAttempt{{
		ID: "attempt-1", Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		StartedAt: at, EndedAt: at,
	}}}
	count, err := adapter.RepriceStored(context.Background(), store)
	if err != nil || count != 0 || store.applied != nil {
		t.Fatalf("empty catalog reprice = %d/%v applied=%#v", count, err, store.applied)
	}
}

// 早于目录起始日的历史调用按最早已知价外推后,ResolveModel(建快照)与 Estimate
// (写 pricing_snapshot_id)必须落在同一条目上——两边不一致会写出指向空快照的
// 外键(network_attempts.pricing_snapshot_id REFERENCES pricing_snapshots(id))。
func TestRepriceStoredExtrapolatesBeforeCatalogStartWithMatchingSnapshot(t *testing.T) {
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: fableCatalogFrom(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	store := &repriceStoreStub{unpriced: []usage.NetworkAttempt{{
		ID: "attempt-1", Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		StartedAt: at, EndedAt: at, TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(1_000_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite5m: usage.Int64(0), InputCacheWrite1h: usage.Int64(0),
			OutputNonReasoning: usage.Int64(100_000),
		},
		CostUnknownReason: "model_unpriced",
	}}}

	count, err := adapter.RepriceStored(context.Background(), store)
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
