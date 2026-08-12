package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

type costExpectation struct {
	microUSD int64
	nanoUSD  int64
}

func assertExactCost(t *testing.T, result pricing.Result, want costExpectation) {
	t.Helper()
	if !result.Coverage || result.CostMicroUSD == nil || result.CostNanoUSD == nil {
		t.Fatalf("result not exact: %#v", result)
	}
	if *result.CostMicroUSD != want.microUSD || *result.CostNanoUSD != want.nanoUSD {
		t.Fatalf("cost = %d micro/%d nano, want %d/%d", *result.CostMicroUSD, *result.CostNanoUSD, want.microUSD, want.nanoUSD)
	}
}

func known(values ...int64) pricing.TokenBreakdown {
	if len(values) != 7 {
		panic("known requires seven token components")
	}
	return pricing.KnownTokenBreakdown(pricing.KnownTokenInput{
		InputNonCached: values[0], CacheRead: values[1], CacheWrite: values[2],
		CacheWrite5m: values[3], CacheWrite1h: values[4],
		OutputNonReasoning: values[5], OutputReasoning: values[6],
	})
}

func tokens(value int64) *int64 {
	return &value
}
