package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestCommunityAnthropicOneHourWriteUsesTableOrOfficialDouble(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	opus := communityEntry(t, table, "anthropic", "claude-opus-5-5")
	if rate(opus.Rates.CacheWrite1h) != "8" {
		t.Fatalf("explicit 1h write = %q", rate(opus.Rates.CacheWrite1h))
	}
	// 原表缺 above_1hr:按官方规则取 2× input。
	fable := communityEntry(t, table, "anthropic", "claude-fable-5-1")
	if rate(fable.Rates.CacheWrite1h) != "20" || rate(fable.Rates.CacheWrite5m) != "12.5" ||
		rate(fable.Rates.CacheRead) != "0.25" || fable.LongContext != nil {
		t.Fatalf("derived fable rates = %#v", fable.Rates)
	}
}

// Anthropic 的 200k 档不论扁平与否都不进规则,按基础价计并由结果标「近似」。
func TestCommunityAnthropicIgnores200kTier(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	for _, model := range []string{"claude-sonnet-4-5", "claude-haiku-flat"} {
		entry := communityEntry(t, table, "anthropic", model)
		if entry.LongContext != nil {
			t.Errorf("%s got long-context rule %#v", model, entry.LongContext)
		}
	}
	sonnet := communityEntry(t, table, "anthropic", "claude-sonnet-4-5")
	if rate(sonnet.Rates.Input) != "3" || rate(sonnet.Rates.Output) != "15" || rate(sonnet.Rates.CacheWrite1h) != "6" {
		t.Fatalf("sonnet base rates = %#v", sonnet.Rates)
	}
}

func TestCommunityOpenAI272kRuleNeedsCleanConsistentRatios(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	sol := communityEntry(t, table, "openai", "gpt-6-sol")
	want := pricing.LongContextRule{Scope: "request", ThresholdTokens: 272000,
		InputMultiplier: "2", OutputMultiplier: "1.5", Status: "active"}
	if sol.LongContext == nil || *sol.LongContext != want {
		t.Fatalf("gpt-6-sol rule = %#v", sol.LongContext)
	}
	// 比值不干净、只给了一档、缓存高档倍率与输入不一致:条目保留,规则不带。
	for _, model := range []string{"gpt-unclean", "gpt-half-tier", "gpt-cache-mismatch"} {
		entry := communityEntry(t, table, "openai", model)
		if entry.LongContext != nil || rate(entry.Rates.Input) != "2" {
			t.Errorf("%s rule=%#v input=%q", model, entry.LongContext, rate(entry.Rates.Input))
		}
	}
}
