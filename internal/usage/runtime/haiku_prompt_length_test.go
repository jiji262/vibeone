package runtime

import (
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// Haiku 5.5 按「整次请求的提示长度」分档,官方口径计入缓存读与缓存写
// (platform.claude.com pricing 页「Long context pricing」节,2026-10-09 核对)。
// 未缓存输入只有 4 万,加上缓存读写超过 10 万,必须按高档计价。
func TestHaikuPromptLengthCountsCacheTokens(t *testing.T) {
	at := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	tokens := usage.TokenUsage{
		InputNonCached: usage.Int64(40_000), InputCacheRead: usage.Int64(50_000),
		InputCacheWrite5m: usage.Int64(15_000), InputCacheWrite1h: usage.Int64(0),
		OutputNonReasoning: usage.Int64(1_000),
	}
	if err := usage.ValidateTokenUsage(tokens); err != nil {
		t.Fatalf("fixture is not a valid ingest shape: %v", err)
	}
	attempt := usage.NetworkAttempt{ID: "haiku", Provider: "anthropic", BillingSurface: "api",
		Model: "claude-haiku-5-5", StartedAt: at, EndedAt: at, TokenUsage: tokens}
	if _, _, err := priceAttempt(pricing.Sources{Catalog: testCatalog(t)}, nil, &attempt); err != nil {
		t.Fatal(err)
	}
	// 40k×0.5 + 50k×0.05 + 15k×0.625 + 1k×2.5 = 34,375 µUSD
	if !attempt.CostCovered || attempt.CostMicroUSD == nil || *attempt.CostMicroUSD != 34_375 {
		t.Fatalf("haiku long prompt = %#v", attempt)
	}
	if attempt.CostFormula != "request_input_gt_100000" {
		t.Fatalf("rule = %q", attempt.CostFormula)
	}
}
