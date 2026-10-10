package pricing_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	"cursor/internal/usage/pricing"
)

type communityEstimateCase struct {
	name, provider, model string
	usage                 pricing.TokenBreakdown
	requestInput          int64
	wantRule              string
	wantMicro             int64
}

func TestEstimateResolvedMarksCommunityPrices(t *testing.T) {
	sources := communitySources(t)
	cases := []communityEstimateCase{
		{"超阈值走倍率", "openai", "gpt-6-sol", known(1_000_000, 0, 0, 0, 0, 0, 0), 1_000_000,
			"litellm+request_input_gt_272000", 4_000_000},
		{"阈值内基础档", "openai", "gpt-6-sol", known(1_000_000, 0, 0, 0, 0, 0, 0), 100,
			"litellm+base", 2_000_000},
		{"Anthropic 1h 缓存写", "anthropic", "claude-opus-5-5", known(1_000_000, 0, 0, 0, 1_000_000, 0, 0), 100,
			"litellm+base", 12_000_000},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result := estimateWithSources(t, sources, test)
			if !result.Coverage || result.CostMicroUSD == nil || *result.CostMicroUSD != test.wantMicro ||
				result.Rule != test.wantRule || result.Confidence != pricing.ConfidenceApproximate ||
				result.Source != pricing.CostSourceCommunity || result.CatalogVersion != sources.Community.Version ||
				result.SourceURL != pricing.CommunityTableURL {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func estimateWithSources(t *testing.T, sources pricing.Sources, test communityEstimateCase) pricing.Result {
	t.Helper()
	resolution, found := pricing.ResolveWithSources(sources, pricing.ResolveInput{
		Provider: test.provider, BillingSurface: "api", Model: test.model, At: resolveAt,
	})
	if !found {
		t.Fatalf("%s/%s unresolved", test.provider, test.model)
	}
	requestInput := test.requestInput
	return pricing.EstimateResolved(sources, resolution, pricing.Attempt{
		Provider: test.provider, BillingSurface: "api", Model: test.model, At: resolveAt, Usage: test.usage,
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestInput},
	})
}

func TestEstimateResolvedKeepsCuratedExactAndUnpricedShape(t *testing.T) {
	sources := communitySources(t)
	curated := estimateWithSources(t, sources, communityEstimateCase{provider: "openai", model: "gpt-curated",
		usage: known(1_000_000, 0, 0, 0, 0, 0, 0)})
	if curated.Rule != "base" || curated.Confidence != pricing.ConfidenceExact ||
		curated.Source != pricing.CostSourceCatalog || curated.CatalogVersion != curatedResolveVersion ||
		curated.CostMicroUSD == nil || *curated.CostMicroUSD != 1_000_000 {
		t.Fatalf("curated result = %#v", curated)
	}
	unpriced := pricing.EstimateResolved(sources, pricing.Resolution{}, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex-spark", At: resolveAt,
	})
	if unpriced.Rule != "model_unpriced" || unpriced.Source != pricing.CostSourceNone || unpriced.Coverage ||
		unpriced.Confidence != pricing.ConfidenceUnknown || unpriced.CatalogVersion != curatedResolveVersion {
		t.Fatalf("unpriced result = %#v", unpriced)
	}
}

// 拒算路径保留原始原因,不加 litellm+ 前缀(与外推前缀同一口径),来源仍标社区。
func TestEstimateResolvedCommunityRejectionKeepsReason(t *testing.T) {
	sources := communitySources(t)
	result := estimateWithSources(t, sources, communityEstimateCase{provider: "anthropic",
		model: "claude-opus-5-5", usage: pricing.TokenBreakdown{InputNonCached: tokens(10)}})
	if result.Rule != "canonical_usage_unknown" || result.Coverage ||
		result.Source != pricing.CostSourceCommunity || result.Confidence != pricing.ConfidenceUnknown {
		t.Fatalf("rejection = %#v", result)
	}
}

// 快照外键守护:冻结进 attempt 的 PricingSnapshotID 必须等于 runtime 按
// {catalogVersion: resolution.Version, entry: resolution.Entry} 写出的快照 ID。
func TestEstimateResolvedSnapshotIDMatchesPublicSnapshotDocument(t *testing.T) {
	sources := communitySources(t)
	for _, model := range []string{"gpt-6-sol", "gpt-curated"} {
		input := pricing.ResolveInput{Provider: "openai", BillingSurface: "api", Model: model, At: resolveAt}
		resolution, found := pricing.ResolveWithSources(sources, input)
		if !found {
			t.Fatalf("%s unresolved", model)
		}
		result := pricing.EstimateResolved(sources, resolution, pricing.Attempt{Provider: "openai",
			BillingSurface: "api", Model: model, At: resolveAt, Usage: known(1, 0, 0, 0, 0, 0, 0)})
		payload, err := json.Marshal(struct {
			CatalogVersion string        `json:"catalogVersion"`
			Entry          pricing.Entry `json:"entry"`
		}{resolution.Version, resolution.Entry})
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("sha256:%x", sha256.Sum256(payload))
		if result.PricingSnapshotID != want || result.CanonicalModel != resolution.Entry.CanonicalModel {
			t.Fatalf("%s snapshot=%q want %q", model, result.PricingSnapshotID, want)
		}
	}
}
