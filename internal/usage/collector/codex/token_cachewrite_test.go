package codex

import (
	"testing"

	"cursor/internal/usage"
)

// Codex 的 token_count 载荷穷举了全部 input 分量(input_tokens 及其 cached 子集),
// 协议里根本没有 cache-write 这个概念 —— OpenAI 的自动缓存不单独计写入。
// 但 usage() 曾把三个 cache-write 分量留成 nil("未知"),而 requiredUsageKnown 在
// 「费率存在但 token 未知」时拒绝定价:gpt-5.6-* 目录带 cacheWrite 费率,于是全部
// Codex 尝试都落进 canonical_usage_unknown,面板显示「已定价 0/12122」。
// nil 表示"采不到",0 表示"确实没有"——这里只能是后者。
func TestCodexReportsCacheWriteAsKnownZeroNotUnknown(t *testing.T) {
	got := normalizeCounts(&tokenCounts{
		InputTokens: 1_000, CachedInputTokens: 400, OutputTokens: 200, ReasoningTokens: 50,
	}).usage()

	if got.InputCacheWrite == nil {
		t.Fatal("InputCacheWrite is nil (unknown); Codex never omits input tokens, so it must be a known 0")
	}
	if *got.InputCacheWrite != 0 {
		t.Fatalf("InputCacheWrite = %d, want 0", *got.InputCacheWrite)
	}
	// TTL 表示与 generic 互斥(ValidateTokenUsage),未分类桶只对 Anthropic 有意义。
	if got.InputCacheWrite5m != nil || got.InputCacheWrite1h != nil || got.InputCacheWriteUnknown != nil {
		t.Fatal("TTL and unclassified cache-write buckets must stay nil for OpenAI sources")
	}
	if err := usage.ValidateTokenUsage(got); err != nil {
		t.Fatalf("projected usage fails validation: %v", err)
	}
	if got.InputNonCached == nil || *got.InputNonCached != 600 {
		t.Fatalf("InputNonCached = %v, want 600", got.InputNonCached)
	}
}
