package runtime

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 真机 30797 条 OpenAI 尝试全部 cost_unknown_reason=canonical_usage_unknown,面板
// 显示「已定价 0/12122」。两个独立缺陷叠在一起:采集器把 generic cache-write 报成
// 未知,而 requestInputTotal 又要求五个 cache-write 分量全部非 nil —— 后者对只报
// generic 的 OpenAI 源永远不成立,长上下文规则整片失效。
// 这条走真实嵌入目录 + 真实 Codex 形状,是唯一能同时挡住两者的回归入口。
func TestCodexShapedAttemptPricesExactlyAgainstTheRealCatalog(t *testing.T) {
	catalog := testCatalog(t)
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	for _, model := range []string{"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna"} {
		attempt := usage.NetworkAttempt{
			Provider: "openai", BillingSurface: "api", Model: model, StartedAt: at,
			// 与 codex.tokenTotals.usage() 逐字段一致:TTL 与未分类桶保持 nil。
			TokenUsage: usage.TokenUsage{
				InputNonCached: usage.Int64(600), InputCacheRead: usage.Int64(400),
				InputCacheWrite:    usage.Int64(0),
				OutputNonReasoning: usage.Int64(150), OutputReasoning: usage.Int64(50),
			},
		}
		if err := usage.ValidateTokenUsage(attempt.TokenUsage); err != nil {
			t.Fatalf("%s: fixture is not a valid ingest shape: %v", model, err)
		}
		cost, covered, err := projectCatalogAttempt(context.Background(), pricing.Sources{Catalog: catalog}, nil, attempt)
		if err != nil {
			t.Fatalf("%s: %v", model, err)
		}
		if !covered {
			t.Fatalf("%s: coverage=false; Codex-shaped usage must price exactly", model)
		}
		if cost == nil || *cost <= 0 {
			t.Fatalf("%s: cost = %v, want positive", model, cost)
		}
	}
}

// generic 与 TTL 两种表示互斥,未使用的一侧是「不适用」而不是「未知」。
func TestRequestInputTotalAcceptsGenericOnlyCacheWrite(t *testing.T) {
	total := requestInputTotal(usage.TokenUsage{
		InputNonCached: usage.Int64(600), InputCacheRead: usage.Int64(400),
		InputCacheWrite: usage.Int64(0),
	})
	if total == nil || *total != 1_000 {
		t.Fatalf("requestInputTotal = %v, want 1000", total)
	}
	// 完全没有 cache-write 信息时仍必须是未知。
	if requestInputTotal(usage.TokenUsage{
		InputNonCached: usage.Int64(600), InputCacheRead: usage.Int64(400),
	}) != nil {
		t.Fatal("missing cache-write information must stay unknown")
	}
}
