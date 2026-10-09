package pricing_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

const (
	fixtureUsableEntries  = 11
	fixtureDroppedEntries = 6
)

func loadCommunityFixture(t *testing.T) (pricing.CommunityTable, pricing.CommunityReport) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "litellm-fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	table, report, err := pricing.ParseCommunityTable(raw)
	if err != nil {
		t.Fatalf("parse community fixture: %v", err)
	}
	return table, report
}

func communityEntry(t *testing.T, table pricing.CommunityTable, provider, model string) pricing.Entry {
	t.Helper()
	entry, found := table.Lookup(provider, model)
	if !found {
		t.Fatalf("community entry %s/%s missing", provider, model)
	}
	return entry
}

// 单条非法只丢该条;范围外(前缀 key、非 chat/responses、非 Anthropic/OpenAI、sample_spec)不计数。
func TestParseCommunityTableCountsScopeAndDrops(t *testing.T) {
	table, report := loadCommunityFixture(t)
	if report.Usable != fixtureUsableEntries || report.Dropped != fixtureDroppedEntries ||
		table.Len() != fixtureUsableEntries {
		t.Fatalf("report=%+v len=%d", report, table.Len())
	}
	invalid := []string{"gpt-negative", "gpt-string-cost", "gpt-missing-output",
		"gpt-null-input", "gpt-huge-exponent", "gpt-bad-cache"}
	for _, model := range invalid {
		if _, found := table.Lookup("openai", model); found {
			t.Errorf("invalid entry %q was kept", model)
		}
	}
	outOfScope := []struct{ provider, model string }{
		{"openai", "sample_spec"}, {"openai", "openai/gpt-prefixed"}, {"openai", "gpt-prefixed"},
		{"openai", "text-embedding-3-small"}, {"gemini", "gemini-2.5-pro"}, {"openai", "gpt-image-1"},
	}
	for _, item := range outOfScope {
		if _, found := table.Lookup(item.provider, item.model); found {
			t.Errorf("out-of-scope entry %s/%s was kept", item.provider, item.model)
		}
	}
}

func TestParseCommunityTableMapsBaseRatesAndMetadata(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	opus := communityEntry(t, table, "anthropic", "claude-opus-5-5")
	if rate(opus.Rates.Input) != "4" || rate(opus.Rates.Output) != "20" || rate(opus.Rates.CacheRead) != "0.2" ||
		rate(opus.Rates.CacheWrite5m) != "5" || opus.Rates.CacheWrite != nil || opus.Rates.Tool != nil {
		t.Fatalf("anthropic rates = %#v", opus.Rates)
	}
	sol := communityEntry(t, table, "openai", "gpt-6-sol")
	if rate(sol.Rates.Input) != "2" || rate(sol.Rates.Output) != "10" || rate(sol.Rates.CacheRead) != "0.2" ||
		rate(sol.Rates.CacheWrite) != "2.5" || sol.Rates.CacheWrite5m != nil || sol.Rates.CacheWrite1h != nil {
		t.Fatalf("openai rates = %#v", sol.Rates)
	}
	epoch := time.Unix(0, 0).UTC()
	if sol.BillingSurface != "api" || sol.Region != "global" || sol.Tier != "default" ||
		sol.Currency != "USD" || sol.Unit != "USD/MTok" || sol.ToolUnit != "USD/call" ||
		sol.SourceURL != pricing.CommunityTableURL || !sol.EffectiveFrom.Equal(epoch) ||
		sol.EffectiveFrom.Location() != time.UTC || sol.EffectiveTo != nil || sol.CanonicalModel != "gpt-6-sol" {
		t.Fatalf("community entry metadata = %#v", sol)
	}
}

// 精度:四舍五入到 nano-USD/token,即 USD/MTok 三位小数,.5 向上。
func TestParseCommunityTableRoundsToNanoPrecision(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	entry := communityEntry(t, table, "openai", "gpt-rounding")
	if rate(entry.Rates.Input) != "2.001" || rate(entry.Rates.Output) != "1.234" ||
		rate(entry.Rates.CacheRead) != "0.001" {
		t.Fatalf("rounded rates = %s/%s/%s", rate(entry.Rates.Input), rate(entry.Rates.Output),
			rate(entry.Rates.CacheRead))
	}
}

func TestCommunityLookupNormalizesPrefixAndRequiresProvider(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	for _, model := range []string{"gpt-6-sol", "chatgpt/gpt-6-sol", "openai/gpt-6-sol", " gpt-6-sol "} {
		if _, found := table.Lookup("openai", model); !found {
			t.Errorf("lookup %q missed", model)
		}
	}
	if _, found := table.Lookup("anthropic", "gpt-6-sol"); found {
		t.Fatal("provider mismatch matched")
	}
	var absent *pricing.CommunityTable
	if _, found := absent.Lookup("openai", "gpt-6-sol"); found || absent.Len() != 0 {
		t.Fatal("nil table must be empty")
	}
}

func TestParseCommunityTableSkipsSampleSpecEvenWhenShapedLikeChat(t *testing.T) {
	raw := []byte(`{
		"sample_spec": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06},
		"gpt-real": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06}
	}`)
	table, report, err := pricing.ParseCommunityTable(raw)
	if err != nil || report.Usable != 1 || report.Dropped != 0 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	if _, found := table.Lookup("openai", "sample_spec"); found {
		t.Fatal("sample_spec was indexed")
	}
}

func TestParseCommunityTableRejectsMalformedDocuments(t *testing.T) {
	cases := map[string][]byte{
		"数组":     []byte(`[]`),
		"null":   []byte(`null`),
		"字符串":    []byte(`"text"`),
		"截断":     []byte(`{`),
		"尾随数据":   []byte(`{"a":1} {}`),
		"超过体积上限": bytes.Repeat([]byte(" "), pricing.MaxCommunityTableBytes+1),
	}
	for name, raw := range cases {
		if _, _, err := pricing.ParseCommunityTable(raw); err == nil {
			t.Errorf("%s: malformed table was accepted", name)
		}
	}
}

func TestCommunityTableVersionDerivesFromContentHash(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "litellm-fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	table, _, err := pricing.ParseCommunityTable(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if table.SHA256 != digest || table.Version != pricing.CommunityVersionPrefix+digest[:12] ||
		table.SourceURL != pricing.CommunityTableURL {
		t.Fatalf("table identity = %q/%q/%q", table.Version, table.SHA256, table.SourceURL)
	}
}
