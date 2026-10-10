package pricing_test

import (
	"reflect"
	"testing"

	"cursor/internal/usage/pricing"
)

// 库里存着、键已是官方模型名的别名设置页看不到;投影要把它们报出来,保存其它设置时才不会被删掉。
// 它们在本版本不起作用,但旧版本(精选表里还没有这个模型)仍要用。
func TestProjectionReportsStoredAliasesHiddenByOfficialNames(t *testing.T) {
	stored := map[string]string{
		"claude-opus-5-5":           "claude-opus-4-8", // 新表收录了这个模型
		"anthropic/claude-opus-4-8": "claude-opus-5",   // 归一化后是官方名
		"my-opus":                   "claude-opus-4-8", // 普通别名,设置页可见
	}
	view, err := pricing.BuildPricingSettingsView(loadCatalog(t), pricing.SettingsProjectionInput{
		At: lateCatalogDate, Aliases: map[string]string{"my-opus": "claude-opus-4-8"}, StoredAliases: stored,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"claude-opus-5-5": "claude-opus-4-8", "anthropic/claude-opus-4-8": "claude-opus-5"}
	if !reflect.DeepEqual(view.HiddenAliases, want) {
		t.Fatalf("hidden aliases = %v, want %v", view.HiddenAliases, want)
	}
	if len(view.Aliases) != 1 || view.Aliases[0].Alias != "my-opus" || len(stored) != 3 {
		t.Fatalf("visible aliases = %#v or caller map mutated: %v", view.Aliases, stored)
	}
}
