package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

// 判定某个模型名是否已被当前表收录为另一条官方条目:按查价同一规则归一化,只看快照条目的计费路由。
// 每条反例只违反一个判据。
func TestSnapshotModelSuperseded(t *testing.T) {
	snapshot := appliesFixture(appliesLaunch, nil, "5", "30")
	official := appliesVariant(func(entry *pricing.Entry) {
		entry.CanonicalModel, entry.Aliases = "gpt-6-sol", []string{"gpt-6-sol-2026-09-22"}
	})
	otherRoute := appliesVariant(func(entry *pricing.Entry) {
		entry.CanonicalModel, entry.Tier = "gpt-6-sol", "flex"
	})
	cases := []struct {
		name    string
		entries []pricing.Entry
		model   string
		want    bool
	}{
		{"官方新收录的规范名", []pricing.Entry{snapshot, official}, "gpt-6-sol", true},
		{"官方别名", []pricing.Entry{snapshot, official}, "gpt-6-sol-2026-09-22", true},
		{"带路由前缀", []pricing.Entry{snapshot, official}, "openai/gpt-6-sol", true},
		{"按快照条目本身的名字定价", []pricing.Entry{snapshot, official}, "gpt-5.6-sol", false},
		{"当前表没有这个名字", []pricing.Entry{snapshot}, "gpt-6-sol", false},
		{"只在别的计费路由上收录", []pricing.Entry{snapshot, otherRoute}, "gpt-6-sol", false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog := pricing.Catalog{Version: "2026-10-09", Entries: test.entries}
			if got := pricing.SnapshotModelSuperseded(catalog, snapshot, test.model); got != test.want {
				t.Fatalf("SnapshotModelSuperseded(%q) = %v, want %v", test.model, got, test.want)
			}
		})
	}
}
