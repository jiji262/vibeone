package historymetrics

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeUsageFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write usage file: %v", err)
	}
	return path
}

func rfc3339Ago(duration time.Duration) string {
	return time.Now().UTC().Add(-duration).Format(time.RFC3339Nano)
}

func TestLoadUsageSummaryReadsDailyBuckets(t *testing.T) {
	path := writeUsageFile(t, `{
      "schema_version": 4,
      "updated_at": "2026-08-14T08:36:50.819653Z",
      "totals": {
        "provider_calls": 6153,
        "turns_total": 641,
        "valid_turns_total": 134,
        "invalid_turns_total": 507,
        "input_tokens": 100,
        "output_tokens": 20,
        "cache_read_tokens": 300,
        "cache_write_tokens": 40,
        "total_tokens": 460,
        "cache_read_observed_calls": 6153,
        "cache_read_unknown_calls": 0,
        "cache_write_observed_calls": 6000,
        "cache_write_unknown_calls": 153,
        "cache_complete_observed_calls": 6000,
        "observed_input_tokens": 100,
        "observed_cache_read_tokens": 300,
        "complete_input_tokens": 90,
        "complete_cache_read_tokens": 280,
        "complete_cache_write_tokens": 40
      },
      "daily": [
        {"date": "2026-08-13", "provider_calls": 7, "turns_total": 3, "valid_turns_total": 2,
         "invalid_turns_total": 1, "input_tokens": 40, "output_tokens": 8,
         "cache_read_tokens": 120, "cache_write_tokens": 10, "total_tokens": 178,
         "cache_read_observed_calls": 7, "cache_read_unknown_calls": 0,
         "cache_write_observed_calls": 6, "cache_write_unknown_calls": 1,
         "cache_complete_observed_calls": 6,
         "observed_input_tokens": 40, "observed_cache_read_tokens": 120,
         "complete_input_tokens": 35, "complete_cache_read_tokens": 110, "complete_cache_write_tokens": 10},
        {"date": "2026-08-11", "provider_calls": 6, "turns_total": 2, "valid_turns_total": 2,
         "invalid_turns_total": 0, "input_tokens": 60, "output_tokens": 12,
         "cache_read_tokens": 180, "cache_write_tokens": 30, "total_tokens": 282,
         "cache_read_observed_calls": 6, "cache_read_unknown_calls": 0,
         "cache_write_observed_calls": 5, "cache_write_unknown_calls": 1,
         "cache_complete_observed_calls": 5,
         "observed_input_tokens": 60, "observed_cache_read_tokens": 180,
         "complete_input_tokens": 50, "complete_cache_read_tokens": 160, "complete_cache_write_tokens": 30}
      ]
    }`)

	summary, err := LoadUsageSummary(path)
	if err != nil {
		t.Fatalf("load usage summary: %v", err)
	}

	if summary.UpdatedAt != "2026-08-14T08:36:50.819653Z" {
		t.Fatalf("updated at = %q, want the raw usage.json timestamp", summary.UpdatedAt)
	}
	if len(summary.Daily) != 2 {
		t.Fatalf("daily buckets = %d, want 2", len(summary.Daily))
	}
	// 文件里日期倒序，界面按时间轴画图，读出来必须是升序。
	if summary.Daily[0].Date != "2026-08-11" || summary.Daily[1].Date != "2026-08-13" {
		t.Fatalf("daily dates = %q/%q, want ascending 2026-08-11/2026-08-13",
			summary.Daily[0].Date, summary.Daily[1].Date)
	}

	first := summary.Daily[0]
	if first.ProviderCalls != 6 || first.TurnsTotal != 2 || first.ValidTurnsTotal != 2 || first.InvalidTurnsTotal != 0 {
		t.Fatalf("first bucket counters = %+v", first)
	}
	if first.InputTokens != 60 || first.OutputTokens != 12 || first.CacheReadTokens != 180 || first.CacheWriteTokens != 30 {
		t.Fatalf("first bucket tokens = %+v", first)
	}
	if first.TotalTokens != 282 {
		t.Fatalf("first bucket total tokens = %d, want 282", first.TotalTokens)
	}
	if first.CacheHitRate == nil || *first.CacheHitRate != 180.0/240.0 {
		t.Fatalf("first bucket cache hit rate = %v, want 0.75", first.CacheHitRate)
	}
}

func TestLoadUsageSummaryTotalsStayIntact(t *testing.T) {
	path := writeUsageFile(t, `{
      "schema_version": 4,
      "totals": {
        "provider_calls": 3, "turns_total": 2, "valid_turns_total": 1, "invalid_turns_total": 1,
        "input_tokens": 100, "output_tokens": 20, "cache_read_tokens": 300,
        "cache_write_tokens": 40, "total_tokens": 460,
        "cache_read_observed_calls": 3, "cache_read_unknown_calls": 0,
        "cache_write_observed_calls": 2, "cache_write_unknown_calls": 1,
        "cache_complete_observed_calls": 2,
        "observed_input_tokens": 100, "observed_cache_read_tokens": 300,
        "complete_input_tokens": 80, "complete_cache_read_tokens": 260,
        "complete_cache_write_tokens": 40
      }
    }`)

	summary, err := LoadUsageSummary(path)
	if err != nil {
		t.Fatalf("load usage summary: %v", err)
	}
	if summary.ProviderCallsTotal != 3 || summary.TurnsTotal != 2 {
		t.Fatalf("totals = %+v", summary)
	}
	if summary.PromptTokensTotal != 440 {
		t.Fatalf("prompt tokens total = %d, want 440", summary.PromptTokensTotal)
	}
	if summary.CacheHitRate == nil || *summary.CacheHitRate != 300.0/400.0 {
		t.Fatalf("cache hit rate = %v, want 0.75", summary.CacheHitRate)
	}
	if summary.Daily != nil {
		t.Fatalf("daily = %v, want nil when the file has no daily section", summary.Daily)
	}
}

func TestLoadUsageSummaryLegacyCachePresenceIsUnknown(t *testing.T) {
	path := writeUsageFile(t, `{
      "schema_version": 3,
      "totals": {
        "provider_calls": 3,
        "input_tokens": 100,
        "cache_read_tokens": 300,
        "cache_write_tokens": 40,
        "total_tokens": 440
      },
      "daily": [{
        "date": "2026-08-13",
        "provider_calls": 3,
        "input_tokens": 100,
        "cache_read_tokens": 300,
        "cache_write_tokens": 40,
        "total_tokens": 440
      }]
    }`)

	summary, err := LoadUsageSummary(path)
	if err != nil {
		t.Fatalf("load legacy usage summary: %v", err)
	}
	if summary.CacheHitRate != nil || summary.Daily[0].CacheHitRate != nil {
		t.Fatalf("legacy cache hit rates must be unknown: summary=%v daily=%v", summary.CacheHitRate, summary.Daily[0].CacheHitRate)
	}
	if summary.Cache.ObservedCalls != 0 || summary.Cache.WriteObservedCalls != 0 {
		t.Fatalf("legacy cache observations must remain zero: %+v", summary.Cache)
	}
	if summary.Cache.UnknownCalls != 3 || summary.Cache.WriteUnknownCalls != 3 || summary.Cache.LegacyUnknownCalls != 3 {
		t.Fatalf("legacy cache calls were not classified as unknown: %+v", summary.Cache)
	}
	if summary.Cache.LegacyHitRate == nil || *summary.Cache.LegacyHitRate != 300.0/400.0 {
		t.Fatalf("legacy estimate = %v, want 0.75", summary.Cache.LegacyHitRate)
	}
}

func TestLoadUsageSummaryBuildsRecentObservedWindows(t *testing.T) {
	now := time.Now().UTC()
	oldDate := now.Add(-8 * 24 * time.Hour).Format("2006-01-02")
	weekDate := now.Add(-2 * 24 * time.Hour).Format("2006-01-02")
	today := now.Format("2006-01-02")
	path := writeUsageFile(t, fmt.Sprintf(`{
      "schema_version": 4,
      "totals": {
        "provider_calls": 4,
        "input_tokens": 400,
        "cache_read_tokens": 400,
        "cache_write_tokens": 50,
        "total_tokens": 850,
        "cache_read_observed_calls": 3,
        "cache_read_unknown_calls": 1,
        "cache_write_observed_calls": 1,
        "cache_write_unknown_calls": 3,
        "cache_complete_observed_calls": 1,
        "observed_input_tokens": 300,
        "observed_cache_read_tokens": 400,
        "complete_input_tokens": 100,
        "complete_cache_read_tokens": 200,
        "complete_cache_write_tokens": 50,
        "unknown_prompt_tokens": 100
      },
      "daily": [
        {"date":%q,"provider_calls":1,"input_tokens":100,"cache_read_tokens":100,"total_tokens":200,
         "cache_read_observed_calls":1,"cache_write_unknown_calls":1,
         "observed_input_tokens":100,"observed_cache_read_tokens":100},
        {"date":%q,"provider_calls":1,"input_tokens":100,"cache_read_tokens":100,"total_tokens":200,
         "cache_read_observed_calls":1,"cache_write_unknown_calls":1,
         "observed_input_tokens":100,"observed_cache_read_tokens":100},
        {"date":%q,"provider_calls":2,"input_tokens":200,"cache_read_tokens":200,"cache_write_tokens":50,"total_tokens":450,
         "cache_read_observed_calls":1,"cache_read_unknown_calls":1,
         "cache_write_observed_calls":1,"cache_write_unknown_calls":1,
         "cache_complete_observed_calls":1,
         "observed_input_tokens":100,"observed_cache_read_tokens":200,
         "complete_input_tokens":100,"complete_cache_read_tokens":200,"complete_cache_write_tokens":50,
         "unknown_prompt_tokens":100}
      ],
      "recent_events": [
        {"event_id":"old","kind":"provider_call","at":%q,"input_tokens":100,"cache_read_tokens":100,"total_tokens":200,"cache_read_present":true},
        {"event_id":"week","kind":"provider_call","at":%q,"input_tokens":100,"cache_read_tokens":100,"total_tokens":200,"cache_read_present":true},
        {"event_id":"day","kind":"provider_call","at":%q,"input_tokens":100,"cache_read_tokens":200,"cache_write_tokens":50,"total_tokens":350,"cache_read_present":true,"cache_write_present":true},
        {"event_id":"unknown","kind":"provider_call","at":%q,"input_tokens":100,"total_tokens":100}
      ]
    }`, oldDate, weekDate, today, rfc3339Ago(8*24*time.Hour), rfc3339Ago(2*24*time.Hour), rfc3339Ago(time.Hour), rfc3339Ago(30*time.Minute)))

	summary, err := LoadUsageSummary(path)
	if err != nil {
		t.Fatalf("load usage summary: %v", err)
	}

	last24 := summary.RecentCache.Last24Hours
	if last24.ProviderCalls != 2 || last24.Cache.ObservedCalls != 1 || last24.Cache.UnknownCalls != 1 {
		t.Fatalf("24h window observations = %+v", last24)
	}
	if last24.Cache.Coverage == nil || *last24.Cache.Coverage != 0.5 {
		t.Fatalf("24h read coverage = %v, want 0.5", last24.Cache.Coverage)
	}
	if last24.Cache.WriteCoverage == nil || *last24.Cache.WriteCoverage != 0.5 {
		t.Fatalf("24h write coverage = %v, want 0.5", last24.Cache.WriteCoverage)
	}
	if last24.Cache.HitRate == nil || *last24.Cache.HitRate != 2.0/3.0 {
		t.Fatalf("24h hit rate = %v, want 2/3", last24.Cache.HitRate)
	}

	last7 := summary.RecentCache.Last7Days
	if last7.ProviderCalls != 3 || last7.Cache.ObservedCalls != 2 || last7.Cache.UnknownCalls != 1 {
		t.Fatalf("7d window observations = %+v", last7)
	}
	if last7.Cache.HitRate == nil || *last7.Cache.HitRate != 3.0/5.0 {
		t.Fatalf("7d hit rate = %v, want 0.6", last7.Cache.HitRate)
	}

	lastN := summary.RecentCache.LastN
	if summary.RecentCache.LastNLimit != recentCacheEventWindow || lastN.ProviderCalls != 4 {
		t.Fatalf("recent window = %+v", summary.RecentCache)
	}
	if lastN.Cache.ObservedCalls != 3 || lastN.Cache.WriteObservedCalls != 1 {
		t.Fatalf("recent observations = %+v", lastN)
	}
	if summary.Cache.ObservedCalls != 3 || summary.Cache.WriteObservedCalls != 1 {
		t.Fatalf("all-time observations = %+v", summary.Cache)
	}
}

func TestLoadUsageSummaryUsesWallClockForRecentWindows(t *testing.T) {
	staleDate := time.Now().UTC().Add(-30 * 24 * time.Hour)
	futureDate := time.Now().UTC().Add(24 * time.Hour)
	path := writeUsageFile(t, fmt.Sprintf(`{
      "schema_version": 4,
      "daily": [
        {"date":%q,"provider_calls":1,"input_tokens":100,
         "cache_read_observed_calls":1,"cache_write_unknown_calls":1,
         "observed_input_tokens":100}
      ],
      "recent_events": [
        {"event_id":"stale","kind":"provider_call","at":%q,"input_tokens":100,"cache_read_present":true},
        {"event_id":"future","kind":"provider_call","at":%q,"input_tokens":100,"cache_read_present":true}
      ]
    }`, staleDate.Format("2006-01-02"), staleDate.Format(time.RFC3339Nano), futureDate.Format(time.RFC3339Nano)))

	summary, err := LoadUsageSummary(path)
	if err != nil {
		t.Fatalf("load usage summary: %v", err)
	}
	if summary.RecentCache.Last24Hours.ProviderCalls != 0 || summary.RecentCache.Last7Days.ProviderCalls != 0 {
		t.Fatalf("stale/future data leaked into wall-clock windows: %+v", summary.RecentCache)
	}
	if summary.RecentCache.LastN.ProviderCalls != 2 {
		t.Fatalf("last-N window should remain wall-clock independent: %+v", summary.RecentCache.LastN)
	}
}

func TestLoadUsageSummaryPreservesProviderModelBuckets(t *testing.T) {
	path := writeUsageFile(t, `{
      "schema_version": 4,
      "models": [
        {"provider":"openai","model":"shared-model","provider_calls":1,"input_tokens":100,"total_tokens":100},
        {"provider":"anthropic","model":"shared-model","provider_calls":2,"input_tokens":40,"output_tokens":10,"total_tokens":50}
      ],
      "daily": [{
        "date":"2026-08-14",
        "models": [
          {"provider":"openai","model":"shared-model","provider_calls":1,"input_tokens":100,"total_tokens":100},
          {"provider":"anthropic","model":"shared-model","provider_calls":2,"input_tokens":40,"output_tokens":10,"total_tokens":50}
        ]
      }]
    }`)

	summary, err := LoadUsageSummary(path)
	if err != nil {
		t.Fatalf("load usage summary: %v", err)
	}
	if len(summary.Models) != 2 || len(summary.Daily) != 1 || len(summary.Daily[0].Models) != 2 {
		t.Fatalf("provider/model buckets were merged: models=%+v daily=%+v", summary.Models, summary.Daily)
	}
	buckets := make(map[string]ModelBucket, len(summary.Models))
	for _, bucket := range summary.Models {
		buckets[bucket.Provider+"\x00"+bucket.Model] = bucket
	}
	openAI := buckets["openai\x00shared-model"]
	if openAI.ProviderCalls != 1 || openAI.InputTokens != 100 {
		t.Fatalf("openai bucket = %+v", openAI)
	}
	anthropic := buckets["anthropic\x00shared-model"]
	if anthropic.ProviderCalls != 2 || anthropic.InputTokens != 40 || anthropic.OutputTokens != 10 {
		t.Fatalf("anthropic bucket = %+v", anthropic)
	}
}

func TestLoadUsageSummaryMissingFileIsEmpty(t *testing.T) {
	summary, err := LoadUsageSummary(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("missing usage file must not error: %v", err)
	}
	if summary.TurnsTotal != 0 || len(summary.Daily) != 0 {
		t.Fatalf("summary = %+v, want zero value", summary)
	}
}
