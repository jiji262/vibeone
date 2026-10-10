package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// mainSettingsWhitelist 是 main 分支 usage.Settings.UnmarshalJSON 认得的键,逐层抄自 main 的:
//   - internal/usage/types.go:Settings.UnmarshalJSON(顶层)、validateSettingsSourceFields(sources)
//   - internal/usage/json_values.go:validatePricingJSON、validateCatalogModelJSON、
//     validatePriceEntryJSON(含 rates)、validateUnknownModelJSON
//
// main 那边任何一层多出未知键都整份拒绝,用量功能随之起不来。main 改白名单时这里同步改。
// 取值约定:nil = 任意取值;notNull = 任意非 null 取值;map[string]any = 只允许这些键的对象
// (null 也拒绝,与 main 的 strictJSONObject 一致);[]any{形状} = 元素为该形状的数组。
var mainSettingsWhitelist = map[string]any{
	"sources": map[string]any{
		"claudeCode": mainSourceWhitelist,
		"codex":      mainSourceWhitelist,
	},
	"otelEnabled": nil, "scanIntervalMinutes": nil, "backfillDays": nil, "updatedAt": nil,
	"pricing": map[string]any{
		"catalogVersion": nil, "effectiveAt": nil, "modelAliases": nil,
		"officialModels": []any{map[string]any{"provider": nil, "model": nil, "canonicalModel": nil,
			"value": nil, "billingSurface": nil, "region": nil, "tier": nil}},
		"currentPrices": []any{map[string]any{"provider": nil, "model": nil, "billingSurface": nil,
			"region": nil, "tier": nil, "toolUnit": nil, "sourceUrl": nil, "effectiveAt": nil,
			"effectiveFrom": nil, "effectiveTo": nil,
			"rates": map[string]any{"input": nil, "cacheRead": nil, "cacheWrite": nil,
				"cacheWrite5m": nil, "cacheWrite1h": nil, "output": nil, "tool": nil}}},
		"unknownModels": []any{map[string]any{"provider": nil, "model": nil}},
	},
}

// mainSourceWhitelist:main 的 validateSettingsSourceFields 对这三个键都 rejectNullJSONFields。
var mainSourceWhitelist = map[string]any{"enabled": notNull, "roots": notNull, "autoRoots": notNull}

type nonNullValue struct{}

var notNull = nonNullValue{}

// checkMainReadable 递归核对 JSON 只用 main 白名单里的键;顶层还要求非空且没有 null(main 同样拒绝)。
func checkMainReadable(encoded []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &top); err != nil || len(top) == 0 {
		return fmt.Errorf("top level must be a non-empty object: %v", err)
	}
	for key, value := range top {
		if string(value) == "null" {
			return fmt.Errorf("top-level %q must not be null", key)
		}
	}
	if err := checkShape("$", encoded, mainSettingsWhitelist); err != nil {
		return err
	}
	return checkMainAcceptsAliases(encoded)
}

// checkMainAcceptsAliases 按 main 的做法校验 pricing.modelAliases:main 的 GetSettings、UpdateSettings、
// SetOTelEnabled 都先拿当前精选表跑 ValidateAliasesAgainstCatalog,校验不过设置页整个不可用。
// 表按 mainLoadedCatalog 选;校验函数与 main 的 internal/usage/pricing/alias.go(ValidateAliasesAgainstCatalog、
// buildAliasCatalogIndex、compatibleAlias)逐行相同,main 改这几个函数时这里同步改。
func checkMainAcceptsAliases(encoded []byte) error {
	var row struct {
		Pricing struct {
			ModelAliases map[string]string `json:"modelAliases"`
		} `json:"pricing"`
	}
	if err := json.Unmarshal(encoded, &row); err != nil {
		return err
	}
	catalog, err := mainLoadedCatalog()
	if err != nil {
		return err
	}
	return pricing.ValidateAliasesAgainstCatalog(catalog, time.Now().UTC(), row.Pricing.ModelAliases)
}

// mainLoadedCatalog 照 main 的 Updater.CurrentCatalog(main:internal/usage/pricing/catalog_current.go)选表:
// 已安装文件(appdata.UsagePriceCatalogPath)存在就用它,不比版本、解析失败直接报错;不存在才用内置表
// (副本由 TestMainBuildCatalogCopyMatchesMain 按 SHA-256 钉住)。main 改选表规则时这里同步改。
func mainLoadedCatalog() (pricing.Catalog, error) {
	payload, err := os.ReadFile(appdata.UsagePriceCatalogPath())
	if errors.Is(err, fs.ErrNotExist) {
		return pricing.ParseCatalog(mainBuildCatalogJSON)
	}
	if err != nil {
		return pricing.Catalog{}, err
	}
	return pricing.ParseCatalog(payload)
}

func checkShape(path string, encoded []byte, shape any) error {
	switch want := shape.(type) {
	case nil:
		return nil
	case nonNullValue:
		if string(encoded) == "null" {
			return fmt.Errorf("%s must not be null", path)
		}
	case map[string]any:
		var object map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &object); err != nil || object == nil {
			return fmt.Errorf("%s must be an object", path)
		}
		for key, value := range object {
			child, ok := want[key]
			if !ok {
				return fmt.Errorf("%s.%s is not readable by main", path, key)
			}
			if err := checkShape(path+"."+key, value, child); err != nil {
				return err
			}
		}
	case []any:
		var items []json.RawMessage
		if err := json.Unmarshal(encoded, &items); err != nil {
			return fmt.Errorf("%s must be an array", path)
		}
		for index, item := range items {
			if err := checkShape(fmt.Sprintf("%s[%d]", path, index), item, want[0]); err != nil {
				return err
			}
		}
	}
	return nil
}

// fullyProjectedSettings 是 service 写设置前手里的完整设置:带全部读时投影与社区价字段。
func fullyProjectedSettings() usage.Settings {
	rate := "1.5"
	fetched := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode = usage.SourceSettings{Enabled: true, Roots: []string{"/custom/claude"}, AutoRoots: []string{"/auto/claude"}}
	settings.Sources.Codex = usage.SourceSettings{Enabled: false, AutoRoots: []string{"/auto/codex"}}
	settings.ScanIntervalMinutes, settings.BackfillDays, settings.OTelEnabled = 45, 21, false
	settings.CommunityPriceAutoUpdate = false
	settings.UpdatedAt = time.Date(2026, 10, 9, 1, 2, 3, 0, time.UTC)
	settings.Pricing = usage.PricingSettingsView{
		CatalogVersion: "2026-10-01", EffectiveAt: fetched,
		OfficialModels:  []usage.CatalogModelOption{{Provider: "openai", Model: "gpt-6"}},
		CurrentPrices:   []usage.PriceEntrySummary{{Provider: "openai", Model: "gpt-6", Rates: usage.PriceRates{Input: &rate}}},
		ModelAliases:    map[string]string{"my-model": "gpt-6", "my-opus": "claude-opus-4-8"},
		UnknownModels:   []usage.UnknownModel{{Provider: "x", Model: "y", Count: 3, Reason: "no_public_price"}},
		CommunityTable:  usage.CommunityTableStatus{SHA256: "abc", FetchedAt: &fetched, Entries: 9, AutoUpdate: false},
		CommunityModels: []usage.CommunityModelUsage{{Provider: "x", Model: "z", Count: 2}},
		PriceMismatches: []usage.PriceMismatch{{Provider: "openai", Model: "gpt-6", CatalogRates: usage.PriceRates{Input: &rate}}},
	}
	return settings
}

func writeAndReadUsageRow(t *testing.T, db *Store, settings usage.Settings) []byte {
	t.Helper()
	if err := db.CompareAndSwapSettings(context.Background(), 0, settings); err != nil {
		t.Fatal(err)
	}
	encoded, _, ok := readSettingsRow(t, db, usageSettingsKey)
	if !ok {
		t.Fatal("usage settings row missing")
	}
	return []byte(encoded)
}

func TestPersistedUsageSettingsRowIsReadableByMain(t *testing.T) {
	db := openTestStore(t)
	encoded := writeAndReadUsageRow(t, db, fullyProjectedSettings())
	if err := checkMainReadable(encoded); err != nil {
		t.Fatalf("usage row must stay readable by main builds: %v\n%s", err, encoded)
	}
	defaults := openTestStore(t)
	if err := checkMainReadable(writeAndReadUsageRow(t, defaults, usage.DefaultSettings())); err != nil {
		t.Fatalf("default settings row: %v", err)
	}
}

func TestMainWhitelistCheckerRejectsBranchOnlyKeys(t *testing.T) {
	for _, encoded := range []string{
		`{}`, `{"pricing":null}`, `{"communityPriceAutoUpdate":true}`,
		`{"pricing":{"communityTable":{}}}`,
		`{"pricing":{"unknownModels":[{"model":"m","count":1}]}}`,
		`{"sources":{"claudeCode":{"enabled":true,"discovered":[]}}}`,
		`{"sources":{"codex":{"enabled":true,"roots":null}}}`, `{"sources":{"codex":null}}`,
		`{"pricing":{"currentPrices":[{"rates":{"input":"1","batch":"2"}}]}}`,
		// main 的内置表里没有这个目标;键是 main 的官方模型名。两种 main 都校验不过。
		`{"pricing":{"modelAliases":{"mine":"claude-opus-5-5"}}}`, `{"pricing":{"modelAliases":{"gpt-5":"gpt-5.4"}}}`,
	} {
		if checkMainReadable([]byte(encoded)) == nil {
			t.Fatalf("checker must reject %s", encoded)
		}
	}
	if err := checkMainReadable([]byte(`{"pricing":{"modelAliases":{"any-key":"claude-opus-4-8"},"unknownModels":[{"model":"m"}]}}`)); err != nil {
		t.Fatalf("checker must accept main keys: %v", err)
	}
}

func TestPersistedUsageSettingsRowHoldsOnlyUserState(t *testing.T) {
	db := openTestStore(t)
	encoded := writeAndReadUsageRow(t, db, fullyProjectedSettings())
	var row struct {
		Sources map[string]map[string]json.RawMessage `json:"sources"`
		Pricing map[string]json.RawMessage            `json:"pricing"`
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &top); err != nil || json.Unmarshal(encoded, &row) != nil {
		t.Fatalf("decode row: %v", err)
	}
	assertKeys(t, "top", top, "backfillDays", "otelEnabled", "pricing", "scanIntervalMinutes", "sources", "updatedAt")
	assertKeys(t, "pricing", row.Pricing, "modelAliases")
	assertKeys(t, "claudeCode", row.Sources["claudeCode"], "enabled", "roots")
	assertKeys(t, "codex", row.Sources["codex"], "enabled")
}

func assertKeys[V any](t *testing.T, name string, object map[string]V, want ...string) {
	t.Helper()
	got := make([]string, 0, len(object))
	for key := range object {
		got = append(got, key)
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s keys = %v, want %v", name, got, want)
	}
}

func TestPersistedUsageSettingsRoundTripUserState(t *testing.T) {
	db := openTestStore(t)
	settings := fullyProjectedSettings()
	writeAndReadUsageRow(t, db, settings)
	snapshot, err := db.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := snapshot.Settings
	if !reflect.DeepEqual(got.Sources.ClaudeCode.Roots, []string{"/custom/claude"}) || got.Sources.Codex.Enabled ||
		got.ScanIntervalMinutes != 45 || got.BackfillDays != 21 || got.OTelEnabled || got.CommunityPriceAutoUpdate ||
		!got.UpdatedAt.Equal(settings.UpdatedAt) || !reflect.DeepEqual(got.Pricing.ModelAliases, settings.Pricing.ModelAliases) {
		t.Fatalf("user state lost in round trip: %#v", got)
	}
	if got.Pricing.CatalogVersion != "" || len(got.Pricing.UnknownModels) != 0 || len(got.Pricing.OfficialModels) != 0 {
		t.Fatalf("projection must not be persisted: %#v", got.Pricing)
	}
}
