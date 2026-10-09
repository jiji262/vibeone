package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

// 远程价表不可信:指数越界、字面量过长的价格必须整条丢弃,
// 不能被四舍五入成「已知的 0 价」收下。
func TestParseCommunityTableDropsOutOfRangeLiterals(t *testing.T) {
	raw := []byte(`{
		"gpt-real": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06},
		"gpt-tiny-exponent": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-31, "output_cost_per_token": 2e-06},
		"gpt-huge-exponent": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 0.000000000000000000000000000001e31, "output_cost_per_token": 2e-06},
		"gpt-long-literal": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 0.000000000000000000000000000000000000001, "output_cost_per_token": 2e-06}
	}`)
	table, report, err := pricing.ParseCommunityTable(raw)
	if err != nil || report.Usable != 1 || report.Dropped != 3 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	for _, model := range []string{"gpt-tiny-exponent", "gpt-huge-exponent", "gpt-long-literal"} {
		if _, found := table.Lookup("openai", model); found {
			t.Errorf("%s was indexed despite an out-of-range price", model)
		}
	}
}

// 不在已知前缀表里的路由写法(azure/、ft/ 等)不属于本表范围:不计数、也查不到。
func TestParseCommunityTableIgnoresUnknownRoutePrefixKeys(t *testing.T) {
	raw := []byte(`{
		"gpt-real": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06},
		"azure/gpt-routed": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06}
	}`)
	table, report, err := pricing.ParseCommunityTable(raw)
	if err != nil || report.Usable != 1 || report.Dropped != 0 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	for _, model := range []string{"azure/gpt-routed", "gpt-routed"} {
		if _, found := table.Lookup("openai", model); found {
			t.Errorf("route-prefixed key leaked into the index as %q", model)
		}
	}
}
