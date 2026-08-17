package pricing_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

func TestEmbeddedCatalogMatchesExactModelsAndExplicitAliases(t *testing.T) {
	catalog := loadCatalog(t)
	at := time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)

	exact, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8", At: at})
	if !ok || exact.CanonicalModel != "claude-opus-4-8" {
		t.Fatalf("exact lookup = %#v, %v", exact, ok)
	}
	alias, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8-20260617", At: at})
	if !ok || alias.CanonicalModel != exact.CanonicalModel {
		t.Fatalf("alias lookup = %#v, %v", alias, ok)
	}
	if _, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4", At: at}); ok {
		t.Fatal("family-like prefix must not fuzzy-match a catalog model")
	}
	if _, ok := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex-spark", At: at}); ok {
		t.Fatal("unpriced Spark must not be represented as an official priced entry")
	}
}

// 官方已明确 2/10 的介绍价即长期价,原定 2026-09-01 的涨价取消
// (platform.claude.com/docs/en/about-claude/pricing 注释)。
func TestEmbeddedCatalogSelectsSonnet5EffectivePrice(t *testing.T) {
	catalog := loadCatalog(t)
	for _, at := range []time.Time{
		time.Date(2026, 8, 31, 23, 59, 59, 0, time.UTC),
		time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
	} {
		entry, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5", At: at})
		if !ok || rate(entry.Rates.Input) != "2" || rate(entry.Rates.Output) != "10" {
			t.Fatalf("sonnet-5 at %s = %#v, %v (涨价已取消,应恒为 2/10)", at, entry, ok)
		}
	}
}

func TestEmbeddedCatalogContainsRequiredOfficialRates(t *testing.T) {
	catalog := loadCatalog(t)
	at := time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)
	wants := []struct {
		provider, model                              string
		input, read, write, write5m, write1h, output string
	}{
		{"anthropic", "claude-fable-5", "10", "1", "", "12.5", "20", "50"},
		{"anthropic", "claude-opus-5", "5", "0.5", "", "6.25", "10", "25"},
		{"anthropic", "claude-sonnet-5", "2", "0.2", "", "2.5", "4", "10"},
		{"anthropic", "claude-haiku-4-5", "1", "0.1", "", "1.25", "2", "5"},
		{"openai", "gpt-5.6-sol", "5", "0.5", "6.25", "", "", "30"},
		{"openai", "gpt-5.6-terra", "2", "0.2", "2.5", "", "", "12"},
		{"openai", "gpt-5.6-luna", "0.2", "0.02", "0.25", "", "", "1.2"},
		{"openai", "gpt-5.3-codex", "1.75", "0.175", "", "", "", "14"},
		{"openai", "gpt-5.1-codex-mini", "0.25", "0.025", "", "", "", "2"},
		// 2026-08-17 补入:真机日志里出现过但目录缺失的模型,费率经官方页核实。
		// opus-4-6 用 1M 上下文 GA(2026-03-13)后的统一价——GA 取消了 >200K 溢价。
		// openai 侧一律无缓存写计费,只有缓存读九折。
		{"anthropic", "claude-opus-4-6", "5", "0.5", "", "6.25", "10", "25"},
		{"openai", "gpt-5.2", "1.75", "0.175", "", "", "", "14"},
		{"openai", "gpt-5.4-mini", "0.75", "0.075", "", "", "", "4.5"},
		{"openai", "gpt-5", "1.25", "0.125", "", "", "", "10"},
	}
	for _, want := range wants {
		entry, ok := catalog.Lookup(pricing.LookupInput{Provider: want.provider, BillingSurface: "api", Model: want.model, At: at})
		if !ok {
			t.Fatalf("missing %s/%s", want.provider, want.model)
		}
		assertRequiredRates(t, want.model, entry, []string{want.input, want.read, want.write, want.write5m, want.write1h, want.output})
		assertOfficialProvenance(t, want.provider, want.model, entry)
	}
}

func assertRequiredRates(t *testing.T, model string, entry pricing.Entry, expected []string) {
	t.Helper()
	got := []string{rate(entry.Rates.Input), rate(entry.Rates.CacheRead), rate(entry.Rates.CacheWrite), rate(entry.Rates.CacheWrite5m), rate(entry.Rates.CacheWrite1h), rate(entry.Rates.Output)}
	for index := range got {
		if got[index] != expected[index] {
			t.Fatalf("%s rates = %v, want %v", model, got, expected)
		}
	}
}

func assertOfficialProvenance(t *testing.T, provider, model string, entry pricing.Entry) {
	t.Helper()
	if entry.SourceURL == "" || entry.Currency != "USD" || entry.Unit != "USD/MTok" {
		t.Fatalf("%s missing pricing provenance: %#v", model, entry)
	}
	prefixes := map[string]string{"anthropic": "https://platform.claude.com/", "openai": "https://developers.openai.com/"}
	if !strings.HasPrefix(entry.SourceURL, prefixes[provider]) {
		t.Fatalf("%s source is not official: %s", provider, entry.SourceURL)
	}
}

// entryWithEffectiveTo 基于内嵌 opus-5 条目构造一个带失效时间的合成条目。
func entryWithEffectiveTo(t *testing.T) pricing.Entry {
	t.Helper()
	catalog := loadCatalog(t)
	entry, ok := catalog.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-5", At: catalogDate})
	if !ok {
		t.Fatal("opus-5 entry missing from embedded catalog")
	}
	until := entry.EffectiveFrom.AddDate(1, 0, 0)
	entry.EffectiveTo = &until
	return entry
}

func TestLookupReturnsDeepCopyOfBillingEntry(t *testing.T) {
	catalog := loadCatalog(t)
	entry, _ := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate})
	*entry.Rates.Input = "999"
	entry.Aliases[0] = "mutated"
	entry.SourceURLs = append(entry.SourceURLs, "https://example.com")
	entry.LongContext.InputMultiplier = "999"

	fresh, _ := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate})
	if rate(fresh.Rates.Input) != "5" || fresh.Aliases[0] == "mutated" {
		t.Fatalf("lookup leaked rate/alias mutation: %#v", fresh)
	}
	if fresh.LongContext.InputMultiplier != "2" || len(fresh.SourceURLs) != len(entry.SourceURLs)-1 {
		t.Fatalf("lookup leaked nested mutation: %#v", fresh)
	}
	// EffectiveTo 指针深拷贝:用带 effectiveTo 的合成目录验证(内嵌目录已无此类条目)。
	bounded := entryWithEffectiveTo(t)
	syntheticCatalog := pricing.Catalog{Version: "synthetic", Entries: []pricing.Entry{bounded}}
	mutable, _ := syntheticCatalog.Lookup(pricing.LookupInput{Provider: bounded.Provider,
		BillingSurface: bounded.BillingSurface, Model: bounded.CanonicalModel, At: bounded.EffectiveFrom})
	*mutable.EffectiveTo = mutable.EffectiveFrom
	unchanged, _ := syntheticCatalog.Lookup(pricing.LookupInput{Provider: bounded.Provider,
		BillingSurface: bounded.BillingSurface, Model: bounded.CanonicalModel, At: bounded.EffectiveFrom})
	if !unchanged.EffectiveTo.After(unchanged.EffectiveFrom) {
		t.Fatal("lookup leaked effective date pointer mutation")
	}
}

func loadCatalog(t *testing.T) pricing.Catalog {
	t.Helper()
	catalog, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatalf("load embedded catalog: %v", err)
	}
	if catalog.Version != "2026-08-17" {
		t.Fatalf("catalog version = %q", catalog.Version)
	}
	return catalog
}

func rate(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// GPT-5.x 全系的缓存输入折扣是 0.1×input(官方 prompt-caching 指南原文:
// "Cached input tokens are billed at 0.1× the uncached input token rate")。
// 0.25× 是 GPT-4.1 / o3 世代的旧折扣——第三方工具 ccusage 把它套用到了 GPT-5.x,
// 导致我们与它对账时 OpenAI 侧差 2.5 倍。这条守卫防止把对方的错误回灌进目录。
func TestGPT5CachedInputIsTenPercentOfInput(t *testing.T) {
	catalog := loadCatalog(t)
	at := time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)
	for _, model := range []string{"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna",
		"gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.2", "gpt-5"} {
		entry, ok := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: model, At: at})
		if !ok {
			t.Fatalf("missing openai/%s", model)
		}
		input, cached := mustRate(t, model, entry.Rates.Input), mustRate(t, model, entry.Rates.CacheRead)
		if ratio := cached / input; ratio < 0.0999 || ratio > 0.1001 {
			t.Fatalf("%s cached/input = %.4f (%.4f/%.4f), want 0.1", model, ratio, cached, input)
		}
	}
}

func mustRate(t *testing.T, model string, value *string) float64 {
	t.Helper()
	if value == nil {
		t.Fatalf("%s missing rate", model)
	}
	parsed, err := strconv.ParseFloat(*value, 64)
	if err != nil {
		t.Fatalf("%s rate %q: %v", model, *value, err)
	}
	return parsed
}
