package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// main 构建读设置时拿自己内置的精选表(2026-08-17)校验 pricing.modelAliases,校验不过整个设置页不可用。
// usage 行只留 main 校验得过的别名,其余放独立行,读取时合并回来。

// mainCatalogSHA256 是 main:internal/usage/pricing/catalog/2026-08-17.json 的 SHA-256(git show 核对)。
const mainCatalogSHA256 = "8126806e7aae7ba131578b15fe8297f79f7accd2123864199c12686c450afe22"

// mixedAliases 每一条在 main 内置表下的结论都是对着 main 的表手工核对的,不经被测代码。
var mixedAliases = map[string]string{
	"keep":             "claude-opus-4-8", // 目标在 main 表里 → usage 行
	"claude-opus-5-5":  "claude-opus-4-8", // 键在 main 表里不是官方名 → usage 行(本分支把它当被吞掉的别名)
	"mine":             "claude-opus-5-5", // 目标只在本分支的新表里 → 独立行
	"sol":              "gpt-6-sol",       // 同上
	"gpt-5":            "gpt-5.4",         // 键是 main 的官方模型名 → 独立行
	"gpt-5-2025-08-07": "gpt-5.4",         // 键是 main 官方条目的别名 → 独立行
}

var mixedAliasesForMainRow = map[string]string{"keep": "claude-opus-4-8", "claude-opus-5-5": "claude-opus-4-8"}

var mixedAliasesForOwnRow = map[string]string{"mine": "claude-opus-5-5", "sol": "gpt-6-sol",
	"gpt-5": "gpt-5.4", "gpt-5-2025-08-07": "gpt-5.4"}

func TestMainBuildCatalogCopyMatchesMain(t *testing.T) {
	sum := sha256.Sum256(mainBuildCatalogJSON)
	if got := hex.EncodeToString(sum[:]); got != mainCatalogSHA256 {
		t.Fatalf("main catalog copy drifted: sha256=%s", got)
	}
	catalog, err := pricing.ParseCatalog(mainBuildCatalogJSON)
	if err != nil {
		t.Fatal(err)
	}
	// 判定不带时间维度的前提:表里没有截止日期,全部条目生效之后 main 看到的模型集合不再变。
	for _, entry := range catalog.Entries {
		if entry.EffectiveTo != nil {
			t.Fatalf("main catalog entry %s has effectiveTo; the split must take time into account", entry.CanonicalModel)
		}
	}
}

// 判定不了(这里是表不可用、没有生效时刻)时宁可全部另存,也不让 main 看到它可能校验不过的别名。
func TestMainBuildRefusesEverythingWhenItCannotJudge(t *testing.T) {
	if refuses := (mainBuildAliasCatalog{}).refuses(map[string]string{"keep": "claude-opus-4-8"}); !refuses("keep") {
		t.Fatal("an unusable main catalog must refuse every alias")
	}
}

func aliasesInRow(t *testing.T, encoded string) map[string]string {
	t.Helper()
	var row struct {
		Pricing struct {
			ModelAliases map[string]string `json:"modelAliases"`
		} `json:"pricing"`
	}
	if err := json.Unmarshal([]byte(encoded), &row); err != nil {
		t.Fatalf("decode %s: %v", encoded, err)
	}
	return row.Pricing.ModelAliases
}

func readOwnAliasRow(t *testing.T, db *Store) map[string]string {
	t.Helper()
	encoded, _, ok := readSettingsRow(t, db, mainRejectedAliasesSettingsKey)
	if !ok {
		t.Fatal("main-rejected alias row missing")
	}
	var aliases map[string]string
	if err := json.Unmarshal([]byte(encoded), &aliases); err != nil {
		t.Fatalf("decode alias row %q: %v", encoded, err)
	}
	return aliases
}

func settingsWithAliases(aliases map[string]string) usage.Settings {
	settings := usage.DefaultSettings()
	settings.UpdatedAt = time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	settings.Pricing.ModelAliases = aliases
	return settings
}

func TestAliasesMainRejectsAreStoredInTheirOwnRow(t *testing.T) {
	db := openTestStore(t)
	encoded := string(writeAndReadUsageRow(t, db, settingsWithAliases(mixedAliases)))
	if err := checkMainReadable([]byte(encoded)); err != nil {
		t.Fatalf("usage row must pass main's alias validation: %v\n%s", err, encoded)
	}
	if got := aliasesInRow(t, encoded); !reflect.DeepEqual(got, mixedAliasesForMainRow) {
		t.Fatalf("usage row aliases = %v, want %v", got, mixedAliasesForMainRow)
	}
	if got := readOwnAliasRow(t, db); !reflect.DeepEqual(got, mixedAliasesForOwnRow) {
		t.Fatalf("own row aliases = %v, want %v", got, mixedAliasesForOwnRow)
	}
	snapshot, err := db.LoadSettings(context.Background())
	if err != nil || !reflect.DeepEqual(snapshot.Settings.Pricing.ModelAliases, mixedAliases) {
		t.Fatalf("merged aliases = %v, %v", snapshot.Settings.Pricing.ModelAliases, err)
	}
}

// 切回 main 后用户在 main 上给同一个键配了新目标:main 只写 usage 行,那一条是更新的意图。
func TestLoadSettingsMergesOwnAliasRowWithUsageRowWinning(t *testing.T) {
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey, `{"otelEnabled":true,"pricing":{"modelAliases":{"k":"claude-opus-4-8"}}}`, 3)
	writeRawSettingsRow(t, db, mainRejectedAliasesSettingsKey, `{"k":"claude-opus-5-5","other":"gpt-6-sol"}`, 1)
	snapshot, err := db.LoadSettings(context.Background())
	want := map[string]string{"k": "claude-opus-4-8", "other": "gpt-6-sol"}
	if err != nil || !reflect.DeepEqual(snapshot.Settings.Pricing.ModelAliases, want) {
		t.Fatalf("merged aliases = %v, %v; want %v", snapshot.Settings.Pricing.ModelAliases, err, want)
	}
}

func TestLoadSettingsIgnoresUndecodableOwnAliasRow(t *testing.T) {
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey, `{"otelEnabled":true,"pricing":{"modelAliases":{"k":"claude-opus-4-8"}}}`, 3)
	for _, bad := range []string{`{`, `null`, `[1]`, `{"k":1}`} {
		writeRawSettingsRow(t, db, mainRejectedAliasesSettingsKey, bad, 1)
		snapshot, err := db.LoadSettings(context.Background())
		if err != nil || !reflect.DeepEqual(snapshot.Settings.Pricing.ModelAliases, map[string]string{"k": "claude-opus-4-8"}) {
			t.Fatalf("bad alias row %q: %v, %v", bad, snapshot.Settings.Pricing.ModelAliases, err)
		}
	}
}

func TestSettingsConflictLeavesOwnAliasRowUntouched(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if err := db.CompareAndSwapSettings(ctx, 0, settingsWithAliases(map[string]string{"mine": "claude-opus-5-5"})); err != nil {
		t.Fatal(err)
	}
	err := db.CompareAndSwapSettings(ctx, 7, settingsWithAliases(map[string]string{"sol": "gpt-6-sol"}))
	if !errors.Is(err, ErrSettingsConflict) {
		t.Fatalf("stale revision err = %v", err)
	}
	if got := readOwnAliasRow(t, db); !reflect.DeepEqual(got, map[string]string{"mine": "claude-opus-5-5"}) {
		t.Fatalf("own alias row changed on conflict: %v", got)
	}
}

// 上一版只按白名单收键,main 校验不过的别名仍写在 usage 行里;启动改写要把它们挪出去。
func TestRewriteMovesMainRejectedAliasesOutOfUsageRow(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	writeRawSettingsRow(t, db, usageSettingsKey,
		`{"otelEnabled":true,"pricing":{"modelAliases":{"mine":"claude-opus-5-5","keep":"claude-opus-4-8"}}}`, 3)
	if rewritten, err := db.RewriteLegacySettingsRow(ctx); err != nil || !rewritten {
		t.Fatalf("row with main-rejected aliases must be rewritten: %v, %v", rewritten, err)
	}
	encoded, _, _ := readSettingsRow(t, db, usageSettingsKey)
	if err := checkMainReadable([]byte(encoded)); err != nil {
		t.Fatalf("rewritten row: %v\n%s", err, encoded)
	}
	if got := readOwnAliasRow(t, db); !reflect.DeepEqual(got, map[string]string{"mine": "claude-opus-5-5"}) {
		t.Fatalf("own alias row = %v", got)
	}
	if rewritten, err := db.RewriteLegacySettingsRow(ctx); err != nil || rewritten {
		t.Fatalf("second rewrite must be a no-op: %v, %v", rewritten, err)
	}
}
