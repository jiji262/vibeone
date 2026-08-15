package historymetrics

import (
	"os"
	"path/filepath"
	"testing"
)

func writeUsageFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write usage file: %v", err)
	}
	return path
}

func TestLoadUsageSummaryReadsDailyBuckets(t *testing.T) {
	path := writeUsageFile(t, `{
      "schema_version": 2,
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
        "total_tokens": 460
      },
      "daily": [
        {"date": "2026-08-13", "provider_calls": 7, "turns_total": 3, "valid_turns_total": 2,
         "invalid_turns_total": 1, "input_tokens": 40, "output_tokens": 8,
         "cache_read_tokens": 120, "cache_write_tokens": 10, "total_tokens": 178},
        {"date": "2026-08-11", "provider_calls": 6, "turns_total": 2, "valid_turns_total": 2,
         "invalid_turns_total": 0, "input_tokens": 60, "output_tokens": 12,
         "cache_read_tokens": 180, "cache_write_tokens": 30, "total_tokens": 282}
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
      "totals": {
        "provider_calls": 3, "turns_total": 2, "valid_turns_total": 1, "invalid_turns_total": 1,
        "input_tokens": 100, "output_tokens": 20, "cache_read_tokens": 300,
        "cache_write_tokens": 40, "total_tokens": 460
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

func TestLoadUsageSummaryMissingFileIsEmpty(t *testing.T) {
	summary, err := LoadUsageSummary(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("missing usage file must not error: %v", err)
	}
	if summary.TurnsTotal != 0 || len(summary.Daily) != 0 {
		t.Fatalf("summary = %+v, want zero value", summary)
	}
}
