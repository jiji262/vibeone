package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

// 装着已安装表时 main 只用它(main:internal/usage/pricing/catalog_current.go 的 CurrentCatalog),
// 两个版本都没有删这个文件的代码,内置表不会再回来。所以别名只按已安装表判定:目标只在已安装表里的别名,
// 装着这张表的 main 用得上,不能因为内置表不认就挪出 usage 行——否则用户在 main 上配的别名,
// 本分支每启动一次就从 main 那里消失一次。

var installedOnlyAlias = map[string]string{"mine": "claude-opus-5-5"}

// 前提核对:场景依赖内置表不认、已安装表认这条别名;发布的表变了这里先红,不让后面的断言空转。
func requireInstalledOnlyAlias(t *testing.T, installed []byte) {
	t.Helper()
	now := time.Now().UTC()
	if pricing.ValidateAliasesAgainstCatalog(mustParseCatalog(t, mainBuildCatalogJSON), now, installedOnlyAlias) == nil {
		t.Fatal("the embedded catalog accepts mine; the scenario no longer applies")
	}
	assertAliasesAccepted(t, "installed", installed, installedOnlyAlias)
}

func rewriteSettingsRowOnce(t *testing.T, db *Store) (string, map[string]string) {
	t.Helper()
	if _, err := db.RewriteLegacySettingsRow(context.Background()); err != nil {
		t.Fatal(err)
	}
	encoded, _, _ := readSettingsRow(t, db, usageSettingsKey)
	if err := checkMainReadable([]byte(encoded)); err != nil {
		t.Fatalf("rewritten row: %v\n%s", err, encoded)
	}
	return encoded, readOwnAliasRow(t, db)
}

// 用户在装着新表的 main 上配了 mine → claude-opus-5-5,main 放行;本分支启动改写不能把它挪走。
func TestRewriteKeepsAliasesTheInstalledCatalogAccepts(t *testing.T) {
	payload := publishedCatalogPayload(t)
	requireInstalledOnlyAlias(t, payload)
	installCatalogForMain(t, payload)
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey,
		`{"otelEnabled":true,"pricing":{"modelAliases":{"mine":"claude-opus-5-5"}}}`, 3)
	encoded, own := rewriteSettingsRowOnce(t, db)
	if row := aliasesInRow(t, encoded); !reflect.DeepEqual(row, installedOnlyAlias) {
		t.Fatalf("usage row aliases = %v, want %v\n%s", row, installedOnlyAlias, encoded)
	}
	if len(own) != 0 {
		t.Fatalf("own alias row = %v, want empty", own)
	}
}

// 上一版要求内置表也放行,把 mine 挪进了独立行;装着新表的 main 本来用得上它。启动改写把它挪回 usage 行,
// 再改写一次不再变化。
func TestRewriteMovesAliasesBackOnceTheInstalledCatalogAcceptsThem(t *testing.T) {
	payload := publishedCatalogPayload(t)
	requireInstalledOnlyAlias(t, payload)
	installCatalogForMain(t, payload)
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey,
		`{"otelEnabled":true,"pricing":{"modelAliases":{"keep":"claude-opus-4-8"}}}`, 3)
	writeRawSettingsRow(t, db, mainRejectedAliasesSettingsKey, `{"mine":"claude-opus-5-5"}`, 1)
	encoded, own := rewriteSettingsRowOnce(t, db)
	want := map[string]string{"keep": "claude-opus-4-8", "mine": "claude-opus-5-5"}
	if row := aliasesInRow(t, encoded); !reflect.DeepEqual(row, want) || len(own) != 0 {
		t.Fatalf("usage row aliases = %v, own row = %v; want %v and an empty own row", row, own, want)
	}
	if rewritten, err := db.RewriteLegacySettingsRow(context.Background()); err != nil || rewritten {
		t.Fatalf("second rewrite must be a no-op: %v, %v", rewritten, err)
	}
}

// 装着表时「检查价格表」按已安装表与候选表判定:候选表也放行才留在 usage 行,内置表不参与。
func TestPrepareJudgesAgainstInstalledAndCandidateCatalogs(t *testing.T) {
	payload := publishedCatalogPayload(t)
	requireInstalledOnlyAlias(t, payload)
	installCatalogForMain(t, payload)
	db := openTestStore(t)
	ctx := context.Background()
	aliases := map[string]string{"mine": "claude-opus-5-5", "keep": "claude-opus-4-8"}
	if err := db.CompareAndSwapSettings(ctx, 0, settingsWithAliases(aliases)); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name      string
		candidate []byte
		want      map[string]string
	}{
		{"same as installed", payload, aliases},
		{"refuses mine", mainBuildCatalogJSON, map[string]string{"keep": "claude-opus-4-8"}},
	} {
		if err := db.PrepareSettingsForCatalogInstall(ctx, mustParseCatalog(t, step.candidate)); err != nil {
			t.Fatal(err)
		}
		encoded, _, _ := readSettingsRow(t, db, usageSettingsKey)
		if row := aliasesInRow(t, encoded); !reflect.DeepEqual(row, step.want) {
			t.Fatalf("%s: usage row aliases = %v, want %v", step.name, row, step.want)
		}
	}
}

// 没装已安装表时 main 用内置表:即将安装的候选表认得 mine,也要内置表放行才能留在 usage 行。
// 安装可能失败,失败后 main 仍用内置表,它校验不过 mine 就整个设置页不可用。
func TestPrepareWithoutInstalledCatalogAlsoJudgesAgainstEmbedded(t *testing.T) {
	payload := publishedCatalogPayload(t)
	requireInstalledOnlyAlias(t, payload)
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	ctx := context.Background()
	if err := db.CompareAndSwapSettings(ctx, 0, settingsWithAliases(installedOnlyAlias)); err != nil {
		t.Fatal(err)
	}
	if err := db.PrepareSettingsForCatalogInstall(ctx, mustParseCatalog(t, payload)); err != nil {
		t.Fatal(err)
	}
	encoded, _, _ := readSettingsRow(t, db, usageSettingsKey)
	if row := aliasesInRow(t, encoded); len(row) != 0 {
		t.Fatalf("usage row aliases = %v, want none\n%s", row, encoded)
	}
	if own := readOwnAliasRow(t, db); !reflect.DeepEqual(own, installedOnlyAlias) {
		t.Fatalf("own alias row = %v, want %v", own, installedOnlyAlias)
	}
}
