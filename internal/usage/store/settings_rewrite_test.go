package store

import (
	"context"
	"testing"
)

// 启动时改写旧形态的设置行:用户装上新版本后不改任何设置就切回 main,main 也要读得出来。

func TestRewriteLegacySettingsRowMakesEarlyBranchRowReadableByMain(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	writeRawSettingsRow(t, db, usageSettingsKey, earlyBranchUsageRow, 2)
	rewritten, err := db.RewriteLegacySettingsRow(ctx)
	if err != nil || !rewritten {
		t.Fatalf("early branch row must be rewritten: rewritten=%v err=%v", rewritten, err)
	}
	encoded, revision, _ := readSettingsRow(t, db, usageSettingsKey)
	if err := checkMainReadable([]byte(encoded)); err != nil {
		t.Fatalf("rewritten row must be readable by main: %v\n%s", err, encoded)
	}
	if revision != 3 {
		t.Fatalf("rewrite must bump revision once, got %d", revision)
	}
	if flag, _, _ := readSettingsRow(t, db, communityAutoUpdateSettingsKey); flag != "false" {
		t.Fatalf("legacy auto-update must move to its own row, got %q", flag)
	}
	snapshot, err := db.LoadSettings(ctx)
	if err != nil || snapshot.Settings.CommunityPriceAutoUpdate || snapshot.Settings.ScanIntervalMinutes != 30 ||
		snapshot.Settings.Pricing.ModelAliases["alias"] != "gpt-6" {
		t.Fatalf("user state changed by rewrite: %#v, %v", snapshot.Settings, err)
	}
	// 设置内容没变,不通知前端重读。
	assertJournal(t, db, nil)
}

func TestRewriteLegacySettingsRowRewritesMainRowOnce(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	writeRawSettingsRow(t, db, usageSettingsKey, mainWrittenUsageRow, 5)
	if rewritten, err := db.RewriteLegacySettingsRow(ctx); err != nil || !rewritten {
		t.Fatalf("main row carries projection and must be slimmed: rewritten=%v err=%v", rewritten, err)
	}
	before, revision, _ := readSettingsRow(t, db, usageSettingsKey)
	if rewritten, err := db.RewriteLegacySettingsRow(ctx); err != nil || rewritten {
		t.Fatalf("second rewrite must be a no-op: rewritten=%v err=%v", rewritten, err)
	}
	after, again, _ := readSettingsRow(t, db, usageSettingsKey)
	if after != before || again != revision || revision != 6 {
		t.Fatalf("idempotent rewrite changed the row: %q rev=%d -> %q rev=%d", before, revision, after, again)
	}
}

func TestRewriteLegacySettingsRowLeavesCurrentAndMissingRowsAlone(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if rewritten, err := db.RewriteLegacySettingsRow(ctx); err != nil || rewritten {
		t.Fatalf("missing row: rewritten=%v err=%v", rewritten, err)
	}
	if _, _, ok := readSettingsRow(t, db, usageSettingsKey); ok {
		t.Fatal("rewrite must not create a settings row")
	}
	before := string(writeAndReadUsageRow(t, db, fullyProjectedSettings()))
	if rewritten, err := db.RewriteLegacySettingsRow(ctx); err != nil || rewritten {
		t.Fatalf("current row: rewritten=%v err=%v", rewritten, err)
	}
	if after, revision, _ := readSettingsRow(t, db, usageSettingsKey); after != before || revision != 1 {
		t.Fatalf("current row must stay untouched: %q rev=%d", after, revision)
	}
}

func TestRewriteLegacySettingsRowKeepsUndecodableRow(t *testing.T) {
	db := openTestStore(t)
	const broken = `{"otelEnabled":true,"unexpected":1}`
	writeRawSettingsRow(t, db, usageSettingsKey, broken, 4)
	if rewritten, err := db.RewriteLegacySettingsRow(context.Background()); err == nil || rewritten {
		t.Fatalf("undecodable row: rewritten=%v err=%v", rewritten, err)
	}
	if encoded, revision, _ := readSettingsRow(t, db, usageSettingsKey); encoded != broken || revision != 4 {
		t.Fatalf("undecodable row must stay untouched: %q rev=%d", encoded, revision)
	}
}
