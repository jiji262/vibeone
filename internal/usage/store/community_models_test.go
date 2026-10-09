package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 「按社区价估算的模型」只数已定价、cost_source='litellm' 的调用;未定价与精选价的行不算。
// 查询经社区价快照定位,所以夹具照真实摄入那样让调用引用 version 以 litellm: 开头的快照;
// 只改 cost_source 列造的行没有这样的快照,查询根本看不到它。
func TestCommunityPricedModelsCountsOnlyLitellmAttempts(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if err := db.Ingest(ctx, communityPricedBatch(t)); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		source  string
		covered bool
		want    int
	}{
		{"", true, 0}, {string(pricing.CostSourceCatalog), true, 0},
		{string(pricing.CostSourceCommunity), false, 0}, {string(pricing.CostSourceCommunity), true, 1},
	} {
		if _, err := db.db.ExecContext(ctx, `UPDATE network_attempts SET cost_source=?, cost_covered=? WHERE id=?`,
			step.source, step.covered, "attempt-merge"); err != nil {
			t.Fatal(err)
		}
		models, err := db.CommunityPricedModels(ctx)
		if err != nil || len(models) != step.want {
			t.Fatalf("cost_source=%q covered=%v: community models = %#v, %v", step.source, step.covered, models, err)
		}
	}
	models, err := db.CommunityPricedModels(ctx)
	if err != nil || models[0].Provider != "anthropic" || models[0].Model != "claude-opus" || models[0].Count != 1 {
		t.Fatalf("community models = %#v, %v", models, err)
	}
}

// cost_source 没有索引(迁移 015 不建),统计必须经快照索引定位,不能扫 network_attempts 全表。
// SQLite 在计划里写表别名:全表扫描显示为 SCAN a,所以禁止任何 SCAN 行。
func TestCommunityPricedModelsLocatesRowsThroughSnapshotIndex(t *testing.T) {
	db := openTestStore(t)
	plan := explainQueryPlan(t, db, communityPricedModelsSQL, communityPricedModelsArgs())
	if !strings.Contains(plan, "SEARCH a USING INDEX network_attempts_pricing_snapshot_idx") ||
		strings.Contains(plan, "SCAN ") {
		t.Fatalf("community priced models plan:\n%s", plan)
	}
}

// communityPricedBatch 是 mergeEvidenceBatch 的那条调用,按社区价定价:引用一份 catalogVersion
// 以 pricing.CommunityVersionPrefix 开头的快照,与 runtime 摄入定价落库的形态一致。
func communityPricedBatch(t *testing.T) usage.IngestBatch {
	t.Helper()
	snapshot := communitySnapshotFact(t)
	batch := mergeEvidenceBatch(time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC))
	attempt := &batch.Attempts[0]
	attempt.CostMicroUSD, attempt.CostCovered, attempt.CostFormula = usage.Int64(30), true, "litellm+base"
	attempt.PricingSnapshotID, attempt.CostSource = snapshot.ID, string(pricing.CostSourceCommunity)
	batch.PricingSnapshots = []usage.PricingSnapshot{snapshot}
	return batch
}

// communitySnapshotFact 把 pricingSnapshotFact 的条目换成社区价版本重新封装,ID 与 version 照
// 快照校验的规则(内容 sha256)重算。
func communitySnapshotFact(t *testing.T) usage.PricingSnapshot {
	t.Helper()
	snapshot := pricingSnapshotFact()
	var document struct {
		CatalogVersion string        `json:"catalogVersion"`
		Entry          pricing.Entry `json:"entry"`
	}
	if err := json.Unmarshal([]byte(snapshot.CatalogJSON), &document); err != nil {
		t.Fatal(err)
	}
	document.CatalogVersion = pricing.CommunityVersionPrefix + "0123456789ab"
	payload, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	snapshot.ID, snapshot.Version = "sha256:"+digest, document.CatalogVersion+":"+digest
	snapshot.CatalogJSON = string(payload)
	return snapshot
}
