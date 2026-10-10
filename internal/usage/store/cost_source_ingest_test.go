package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// cost_source 与冻结价同进同退:首次写入原样落库、查询读回;同一 attempt 再次摄入时
// 冻结价不变,来源也必须不变,否则「近似」统计会和费用对不上。
func TestIngestFreezesCostSourceWithPrice(t *testing.T) {
	db := openTestStore(t)
	start := latencyFilter().FromUTC
	requests, attempts := appendLatencyFact(nil, nil, latencyFact{"community", start.Add(5 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, 40})
	attempts[0].CostSource = string(pricing.CostSourceCommunity)
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})

	attempts[0].CostMicroUSD = usage.Int64(99)
	attempts[0].CostSource = string(pricing.CostSourceCatalog)
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})

	detail, err := db.GetRequest(context.Background(), "request-community", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := detail.Attempts[0]
	if got.CostSource != string(pricing.CostSourceCommunity) || tokenValue(got.CostMicroUSD) != 40 {
		t.Fatalf("frozen attempt = source %q cost %d, want litellm/40", got.CostSource, tokenValue(got.CostMicroUSD))
	}
}
