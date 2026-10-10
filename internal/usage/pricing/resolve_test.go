package pricing_test

import (
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

const curatedResolveVersion = "2026-10-09"

var resolveAt = time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)

// curatedForResolve:gpt-curated 从 6/1 起生效;gpt-gap 在 3/1..6/1 之间是价格空档。
// 社区夹具里同名的 gpt-curated / gpt-gap 标价 9,一旦被拿去兜底就能被看出来。
func curatedForResolve() pricing.Catalog {
	one, two, four := "1", "2", "4"
	jan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	mar := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	jun := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	entry := func(model string, from time.Time, output *string) pricing.Entry {
		return pricing.Entry{Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
			CanonicalModel: model, Family: model, EffectiveFrom: from, Currency: "USD",
			Unit: "USD/MTok", ToolUnit: "USD/call", Rates: pricing.Rates{Input: &one, Output: output},
			SourceURL: "https://developers.openai.com/api/docs/models/" + model}
	}
	curated := entry("gpt-curated", jun, &four)
	curated.Aliases = []string{"gpt-curated-2026-06-01"}
	gapEarly := entry("gpt-gap", jan, &two)
	gapEarly.EffectiveTo = &mar
	return pricing.Catalog{Version: curatedResolveVersion,
		Entries: []pricing.Entry{curated, gapEarly, entry("gpt-gap", jun, &two)}}
}

func communitySources(t *testing.T) pricing.Sources {
	t.Helper()
	table, _ := loadCommunityFixture(t)
	return pricing.Sources{Catalog: curatedForResolve(), Community: &table}
}

type resolveCase struct {
	name             string
	provider, model  string
	surface          string
	at               time.Time
	aliases          map[string]string
	noCommunity      bool
	wantFound        bool
	wantSource       pricing.CostSource
	wantModel        string
	wantExtrapolated bool
}

func TestResolveWithSourcesLookupOrder(t *testing.T) {
	april := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	may := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	cases := []resolveCase{
		{name: "精选认识的模型永远用精选价", provider: "openai", model: "gpt-curated",
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated"},
		{name: "早于精选起始日按精选外推", provider: "openai", model: "gpt-curated", at: may,
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated", wantExtrapolated: true},
		{name: "价格空档不拿社区价兜底", provider: "openai", model: "gpt-gap", at: april},
		{name: "别名指向精选", provider: "openai", model: "my-alias", aliases: map[string]string{"my-alias": "gpt-curated"},
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated"},
		{name: "已配别名但目标在空档也不兜底", provider: "openai", model: "gpt-6-sol", at: april,
			aliases: map[string]string{"gpt-6-sol": "gpt-gap"}},
		{name: "精选不认识时用社区价", provider: "openai", model: "gpt-6-sol",
			wantFound: true, wantSource: pricing.CostSourceCommunity, wantModel: "gpt-6-sol"},
		{name: "社区查找走前缀归一化", provider: "openai", model: "chatgpt/gpt-6-sol",
			wantFound: true, wantSource: pricing.CostSourceCommunity, wantModel: "gpt-6-sol"},
		{name: "精选查找走前缀归一化", provider: "openai", model: "openai/gpt-curated",
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated"},
		{name: "provider 不匹配不兜底", provider: "anthropic", model: "gpt-6-sol"},
		{name: "计费面不匹配不兜底", provider: "openai", model: "gpt-6-sol", surface: "subscription"},
		{name: "没有社区表时与原来一致", provider: "openai", model: "gpt-6-sol", noCommunity: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) { assertResolution(t, communitySources(t), test) })
	}
}

func assertResolution(t *testing.T, sources pricing.Sources, test resolveCase) {
	t.Helper()
	if test.noCommunity {
		sources.Community = nil
	}
	input := pricing.ResolveInput{Provider: test.provider, BillingSurface: "api", Model: test.model,
		At: resolveAt, Aliases: test.aliases}
	if test.surface != "" {
		input.BillingSurface = test.surface
	}
	if !test.at.IsZero() {
		input.At = test.at
	}
	resolution, found := pricing.ResolveWithSources(sources, input)
	if found != test.wantFound {
		t.Fatalf("found=%v want %v (resolution=%#v)", found, test.wantFound, resolution)
	}
	if !found {
		return
	}
	wantVersion := curatedResolveVersion
	if test.wantSource == pricing.CostSourceCommunity {
		wantVersion = sources.Community.Version
	}
	if resolution.Source != test.wantSource || resolution.Entry.CanonicalModel != test.wantModel ||
		resolution.Extrapolated != test.wantExtrapolated || resolution.Version != wantVersion {
		t.Fatalf("resolution = %#v", resolution)
	}
}
