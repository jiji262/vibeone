package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestValidateCommunityReportEnforcesFloorAndShrink(t *testing.T) {
	cases := []struct {
		name     string
		usable   int
		previous int
		wantErr  bool
	}{
		{"首次拉取刚好达到下限", pricing.MinCommunityEntries, 0, false},
		{"首次拉取低于下限", pricing.MinCommunityEntries - 1, 0, true},
		{"恰好剩一半仍可接受", 60, 120, false},
		{"不足上次一半视为骤减", 59, 120, true},
		{"条目增长", 130, 120, false},
	}
	for _, test := range cases {
		err := pricing.ValidateCommunityReport(pricing.CommunityReport{Usable: test.usable}, test.previous)
		if (err != nil) != test.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", test.name, err, test.wantErr)
		}
	}
}
