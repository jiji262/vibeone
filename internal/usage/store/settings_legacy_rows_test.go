package store

import (
	"context"
	"strings"
	"testing"
)

// 旧版本写进 key="usage" 那一行的样子:读得出来,且下一次写入后只剩 main 认得的键。

// mainWrittenUsageRow 是 main 构建写出的整份投影(unknownModels 只有 provider/model)。
const mainWrittenUsageRow = `{"sources":{"claudeCode":{"enabled":true,"roots":["/custom/claude"],"autoRoots":["/auto/claude"]},` +
	`"codex":{"enabled":false}},"otelEnabled":true,"scanIntervalMinutes":45,"backfillDays":21,` +
	`"updatedAt":"2026-09-01T00:00:00Z","pricing":{"catalogVersion":"2026-08-01","effectiveAt":"2026-08-01T00:00:00Z",` +
	`"officialModels":[{"provider":"openai","model":"gpt-6","canonicalModel":"gpt-6","value":"openai/gpt-6"}],` +
	`"currentPrices":[{"provider":"openai","model":"gpt-6","rates":{"input":"1.5","output":"6"},"sourceUrl":"",` +
	`"effectiveAt":"2026-08-01T00:00:00Z"}],"modelAliases":{"my-model":"gpt-6"},` +
	`"unknownModels":[{"provider":"x","model":"y"}]}}`

// earlyBranchUsageRow 是本分支早期开发版写出的整份投影,开关还在 usage 行里。
const earlyBranchUsageRow = `{"sources":{"claudeCode":{"enabled":true},"codex":{"enabled":true}},"otelEnabled":true,` +
	`"scanIntervalMinutes":30,"backfillDays":90,"communityPriceAutoUpdate":false,"updatedAt":"2026-10-05T00:00:00Z",` +
	`"pricing":{"catalogVersion":"2026-10-01","effectiveAt":"2026-10-01T00:00:00Z","officialModels":[],"currentPrices":[],` +
	`"modelAliases":{"alias":"gpt-6"},"unknownModels":[{"provider":"x","model":"y","count":3,"reason":"no_public_price"}],` +
	`"communityTable":{"sha256":"abc","fetchedAt":"2026-10-04T00:00:00Z","entries":9,"autoUpdate":false},` +
	`"communityModels":[{"provider":"x","model":"z","count":2}],` +
	`"priceMismatches":[{"provider":"openai","model":"gpt-6","catalogRates":{"input":"1"},"communityRates":{"input":"2"}}]}}`

func TestLoadSettingsReadsMainWrittenRowAndRewritesForMain(t *testing.T) {
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey, mainWrittenUsageRow, 5)
	snapshot := rewriteLegacyRow(t, db)
	if snapshot.Settings.ScanIntervalMinutes != 45 || snapshot.Settings.Pricing.ModelAliases["my-model"] != "gpt-6" ||
		!snapshot.Settings.CommunityPriceAutoUpdate {
		t.Fatalf("main row decoded as %#v", snapshot.Settings)
	}
}

func TestLoadSettingsReadsEarlyBranchRowAndMovesAutoUpdateOut(t *testing.T) {
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey, earlyBranchUsageRow, 2)
	snapshot := rewriteLegacyRow(t, db)
	if snapshot.Settings.CommunityPriceAutoUpdate || snapshot.Settings.Pricing.ModelAliases["alias"] != "gpt-6" {
		t.Fatalf("early branch row decoded as %#v", snapshot.Settings)
	}
	if flag, _, _ := readSettingsRow(t, db, communityAutoUpdateSettingsKey); flag != "false" {
		t.Fatalf("legacy auto-update must move to its own row, got %q", flag)
	}
}

// rewriteLegacyRow 读旧行、原样写回一次、再读一次;返回第二次读到的快照。
func rewriteLegacyRow(t *testing.T, db *Store) SettingsSnapshot {
	t.Helper()
	ctx := context.Background()
	snapshot, err := db.LoadSettings(ctx)
	if err != nil {
		t.Fatalf("legacy row must load: %v", err)
	}
	if err := db.CompareAndSwapSettings(ctx, snapshot.Revision, snapshot.Settings); err != nil {
		t.Fatal(err)
	}
	encoded, _, _ := readSettingsRow(t, db, usageSettingsKey)
	if err := checkMainReadable([]byte(encoded)); err != nil {
		t.Fatalf("rewritten row must be readable by main: %v\n%s", err, encoded)
	}
	if strings.Contains(encoded, "communityPriceAutoUpdate") {
		t.Fatalf("rewritten row still carries the auto-update flag: %s", encoded)
	}
	reloaded, err := db.LoadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return reloaded
}
