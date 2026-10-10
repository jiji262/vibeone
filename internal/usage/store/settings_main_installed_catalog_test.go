package store

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/pricing"
)

// main 读设置时用的不一定是它的内置表:main 的 CurrentCatalog 只要已安装文件存在就用它(不比版本),
// 而本分支「检查价格表」装的正是同一个文件。别名能不能留在 usage 行,要按 main 实际会加载的表判定。

// 三条别名在两张表下的结论都对着表手工核对过,不经被测代码。装着新表时 main 只用新表,内置表不参与。
var aliasesAcrossCatalogs = map[string]string{
	"claude-opus-5-5": "claude-opus-4-8", // 内置表放行;新表里键是官方模型名 → 独立行
	"mine":            "claude-opus-5-5", // 新表放行;内置表里没有这个目标 → usage 行
	"keep":            "claude-opus-4-8", // 两张表都放行 → usage 行
}

// publishedCatalogPayload 是发版工作流发布的精选表原文(release-usage-catalog.yml 从这个目录取唯一一个 json)。
func publishedCatalogPayload(t *testing.T) []byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "pricing", "catalog", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("published catalog files = %v, %v", paths, err)
	}
	payload, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// installCatalogForMain 把表放到 main 与本分支共用的已安装位置。HOME 换成本测试独占的临时目录。
func installCatalogForMain(t *testing.T, payload []byte) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appdata.UsagePriceCatalogPath(), payload, 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustParseCatalog(t *testing.T, payload []byte) pricing.Catalog {
	t.Helper()
	catalog, err := pricing.ParseCatalog(payload)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

// 前提核对:场景依赖新表把 claude-opus-5-5 收录为官方模型。
func requireOfficialModel(t *testing.T, catalog pricing.Catalog, model string) {
	t.Helper()
	for _, entry := range catalog.Entries {
		if entry.CanonicalModel == model {
			return
		}
	}
	t.Fatalf("catalog %s does not list %s; the scenario no longer applies", catalog.Version, model)
}

func assertAliasesAccepted(t *testing.T, name string, payload []byte, aliases map[string]string) {
	t.Helper()
	if err := pricing.ValidateAliasesAgainstCatalog(mustParseCatalog(t, payload), time.Now().UTC(), aliases); err != nil {
		t.Fatalf("%s catalog rejects usage-row aliases %v: %v", name, aliases, err)
	}
}

// 判定器本身:装了新表之后,main 认的是已安装文件,不再是内置表。
func TestMainOracleUsesInstalledCatalogLikeMain(t *testing.T) {
	installCatalogForMain(t, publishedCatalogPayload(t))
	if checkMainReadable([]byte(`{"pricing":{"modelAliases":{"claude-opus-5-5":"claude-opus-4-8"}}}`)) == nil {
		t.Fatal("oracle must judge against the installed catalog, which lists claude-opus-5-5")
	}
	if err := checkMainReadable([]byte(`{"pricing":{"modelAliases":{"mine":"claude-opus-5-5"}}}`)); err != nil {
		t.Fatalf("installed catalog accepts mine: %v", err)
	}
}

// 用户在 main 上配了 claude-opus-5-5 → claude-opus-4-8,在本分支装上新表:usage 行按已安装表判定,
// 新表不认的挪走,只有新表认得的(mine)留下——装着这张表的 main 用得上它。
func TestUsageRowKeepsAliasesTheInstalledCatalogAccepts(t *testing.T) {
	payload := publishedCatalogPayload(t)
	requireOfficialModel(t, mustParseCatalog(t, payload), "claude-opus-5-5")
	installCatalogForMain(t, payload)
	db := openTestStore(t)
	encoded := writeAndReadUsageRow(t, db, settingsWithAliases(aliasesAcrossCatalogs))
	if err := checkMainReadable(encoded); err != nil {
		t.Fatalf("main with the installed catalog must accept the usage row: %v\n%s", err, encoded)
	}
	row := aliasesInRow(t, string(encoded))
	if want := map[string]string{"keep": "claude-opus-4-8", "mine": "claude-opus-5-5"}; !reflect.DeepEqual(row, want) {
		t.Fatalf("usage row aliases = %v, want %v", row, want)
	}
	wantOwn := map[string]string{"claude-opus-5-5": "claude-opus-4-8"}
	if got := readOwnAliasRow(t, db); !reflect.DeepEqual(got, wantOwn) {
		t.Fatalf("own alias row = %v, want %v", got, wantOwn)
	}
	snapshot, err := db.LoadSettings(context.Background())
	if err != nil || !reflect.DeepEqual(snapshot.Settings.Pricing.ModelAliases, aliasesAcrossCatalogs) {
		t.Fatalf("merged aliases = %v, %v", snapshot.Settings.Pricing.ModelAliases, err)
	}
}

// 已经落进这种状态的用户:启动改写按已安装表把别名挪出 usage 行,不等下一次保存。
func TestRewriteMovesAliasesTheInstalledCatalogRefuses(t *testing.T) {
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey,
		`{"otelEnabled":true,"pricing":{"modelAliases":{"claude-opus-5-5":"claude-opus-4-8"}}}`, 3)
	installCatalogForMain(t, publishedCatalogPayload(t))
	if rewritten, err := db.RewriteLegacySettingsRow(context.Background()); err != nil || !rewritten {
		t.Fatalf("row with aliases the installed catalog refuses must be rewritten: %v, %v", rewritten, err)
	}
	encoded, _, _ := readSettingsRow(t, db, usageSettingsKey)
	if err := checkMainReadable([]byte(encoded)); err != nil {
		t.Fatalf("rewritten row: %v\n%s", err, encoded)
	}
}

// 已安装文件在却读不出、解析不了时,判定不了 main 会用哪张表:宁可全部另存。
func TestAliasesAllStoredApartWhenInstalledCatalogIsUnusable(t *testing.T) {
	installCatalogForMain(t, []byte(`{`))
	db := openTestStore(t)
	encoded := string(writeAndReadUsageRow(t, db, settingsWithAliases(map[string]string{"keep": "claude-opus-4-8"})))
	if row := aliasesInRow(t, encoded); len(row) != 0 {
		t.Fatalf("usage row aliases = %v, want none", row)
	}
	if got := readOwnAliasRow(t, db); !reflect.DeepEqual(got, map[string]string{"keep": "claude-opus-4-8"}) {
		t.Fatalf("own alias row = %v", got)
	}
}

// 已安装的表可能带将来才生效或到期的条目;main 现在与今后任何时刻校验都得通过。
func TestRefusedAliasesCoverNowAndEveryFutureExpiry(t *testing.T) {
	now := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	expiry := now.Add(2 * time.Hour)
	catalog := pricing.Catalog{Version: "2026-10-10", Entries: []pricing.Entry{
		{CanonicalModel: "steady", EffectiveFrom: now.Add(-time.Hour)},
		{CanonicalModel: "upcoming", EffectiveFrom: now.Add(time.Hour)},
		{CanonicalModel: "expiring", EffectiveFrom: now.Add(-time.Hour), EffectiveTo: &expiry},
	}}
	aliases := map[string]string{"a": "steady", "b": "upcoming", "c": "expiring"}
	refused, ok := refusedByCatalogs([]pricing.Catalog{catalog}, now, aliases)
	want := map[string]struct{}{"b": {}, "c": {}}
	if !ok || !reflect.DeepEqual(refused, want) {
		t.Fatalf("refused = %v, %v; want %v", refused, ok, want)
	}
}

// 判定不了(这里是没有生效时刻)时调用方要全部另存,也不让 main 看到它可能校验不过的别名。
func TestRefusedAliasesReportsWhenItCannotJudge(t *testing.T) {
	if _, judged := refusedByCatalogs([]pricing.Catalog{{}}, time.Time{}, map[string]string{"keep": "claude-opus-4-8"}); judged {
		t.Fatal("a catalog that cannot be judged must not produce a verdict")
	}
}

// 「检查价格表」装新表之前:按候选表把 main 会校验不过的别名先挪出 usage 行,装上之后 main 照样能用。
func TestPrepareSettingsForCatalogInstallMovesAliasesTheCandidateRefuses(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	aliases := map[string]string{"claude-opus-5-5": "claude-opus-4-8", "keep": "claude-opus-4-8"}
	if err := db.CompareAndSwapSettings(ctx, 0, settingsWithAliases(aliases)); err != nil {
		t.Fatal(err)
	}
	payload := publishedCatalogPayload(t)
	if err := db.PrepareSettingsForCatalogInstall(ctx, mustParseCatalog(t, payload)); err != nil {
		t.Fatal(err)
	}
	encoded, _, _ := readSettingsRow(t, db, usageSettingsKey)
	row := aliasesInRow(t, encoded)
	assertAliasesAccepted(t, "candidate", payload, row)
	assertAliasesAccepted(t, "embedded", mainBuildCatalogJSON, row)
	if got := readOwnAliasRow(t, db); !reflect.DeepEqual(got, map[string]string{"claude-opus-5-5": "claude-opus-4-8"}) {
		t.Fatalf("own alias row = %v", got)
	}
	snapshot, err := db.LoadSettings(ctx)
	if err != nil || !reflect.DeepEqual(snapshot.Settings.Pricing.ModelAliases, aliases) {
		t.Fatalf("merged aliases = %v, %v", snapshot.Settings.Pricing.ModelAliases, err)
	}
}

func TestPrepareSettingsForCatalogInstallWithoutSettingsRowWritesNothing(t *testing.T) {
	db := openTestStore(t)
	if err := db.PrepareSettingsForCatalogInstall(context.Background(), mustParseCatalog(t, publishedCatalogPayload(t))); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := readSettingsRow(t, db, usageSettingsKey); ok {
		t.Fatal("preparing for an install must not create a settings row")
	}
}
