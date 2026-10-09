package runtime

import (
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 冻结价时同时冻结来源;算不出价的不带来源,哪怕解析时落在了某张表上。
func TestFreezeAttemptPriceRecordsCostSource(t *testing.T) {
	cases := []struct {
		name   string
		result pricing.Result
		want   string
	}{
		{"catalog", pricing.Result{CostMicroUSD: usage.Int64(10), Coverage: true, Rule: "base",
			Source: pricing.CostSourceCatalog}, "catalog"},
		{"community", pricing.Result{CostMicroUSD: usage.Int64(10), Coverage: true, Rule: "litellm+base",
			Source: pricing.CostSourceCommunity}, "litellm"},
		{"uncovered", pricing.Result{Rule: "canonical_usage_unknown", Source: pricing.CostSourceCommunity}, ""},
	}
	for _, item := range cases {
		attempt := usage.NetworkAttempt{CostSource: "stale"}
		freezeAttemptPrice(&attempt, item.result)
		if attempt.CostSource != item.want {
			t.Fatalf("%s: cost source = %q, want %q", item.name, attempt.CostSource, item.want)
		}
	}
}
