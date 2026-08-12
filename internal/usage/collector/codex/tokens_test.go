package codex

import (
	"context"
	"math"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func TestNormalizeInclusiveCountsClampsNegativeAndOversizedParts(t *testing.T) {
	got := normalizeCounts(&tokenCounts{
		InputTokens: 3, CachedInputTokens: 5, OutputTokens: 2, ReasoningTokens: 4,
	})
	if got.InputNonCached != 0 || got.InputCacheRead != 3 || got.OutputNonReasoning != 0 || got.OutputReasoning != 2 {
		t.Fatalf("normalized inclusive counts = %#v", got)
	}
	negative := normalizeCounts(&tokenCounts{
		InputTokens: -1, CachedInputTokens: -2, OutputTokens: -3, ReasoningTokens: -4,
	})
	if negative != (tokenTotals{}) {
		t.Fatalf("negative counts = %#v, want zero", negative)
	}
}

func TestCumulativeDeltaClampsOnlyDecreasedComponent(t *testing.T) {
	previous := &tokenCounts{InputTokens: 100, CachedInputTokens: 50, OutputTokens: 20, ReasoningTokens: 5}
	current := &tokenCounts{InputTokens: 110, CachedInputTokens: 40, OutputTokens: 25, ReasoningTokens: 5}
	got, duplicate := selectCounts(tokenInfo{Total: current}, previous)
	if duplicate || got == nil {
		t.Fatalf("delta result = %#v, duplicate %v", got, duplicate)
	}
	if got.InputTokens != 10 || got.CachedInputTokens != 0 || got.OutputTokens != 5 || got.ReasoningTokens != 0 {
		t.Fatalf("component delta = %#v", got)
	}
}

func TestCumulativeDeltaTreatsNegativeBaselineAsZeroWithoutOverflow(t *testing.T) {
	got := subtractCounts(
		&tokenCounts{InputTokens: math.MaxInt64},
		&tokenCounts{InputTokens: math.MinInt64},
	)
	if got.InputTokens != math.MaxInt64 {
		t.Fatalf("overflow-safe delta = %d, want %d", got.InputTokens, int64(math.MaxInt64))
	}
}

func TestTokenTotalOverflowIsSkippedWithoutAdvancingInvalidUsage(t *testing.T) {
	content := baseMeta("overflow-session") + "\n" +
		`{"timestamp":"2026-08-09T08:00:01Z","type":"turn_context","payload":{"model":"gpt-5.6"}}` + "\n" +
		`{"timestamp":"2026-08-09T08:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":` + itoa64(math.MaxInt64-1) + `}}}}` + "\n" +
		`{"timestamp":"2026-08-09T08:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":2}}}}` + "\n"
	home, _ := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	collector := New()
	candidates, err := collector.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	batch, report, err := collector.Scan(context.Background(), candidates[0], base.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 1 || value(batch.Sessions[0].TokenUsage.InputNonCached) != math.MaxInt64-1 {
		t.Fatalf("overflow facts = %#v/%#v", batch.Requests, batch.Sessions)
	}
	if report.Skipped != 1 || len(report.Warnings) != 1 || batch.Checkpoint == nil {
		t.Fatalf("overflow report/checkpoint = %#v/%#v", report, batch.Checkpoint)
	}
}
