package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 社区价自动更新开关存在独立一行;这些测试直接读写 settings 表,核对行级语义。

func readSettingsRow(t *testing.T, db *Store, key string) (string, uint64, bool) {
	t.Helper()
	var encoded string
	var revision uint64
	err := db.db.QueryRow(`SELECT value_json,revision FROM settings WHERE key=?`, key).Scan(&encoded, &revision)
	if err != nil {
		return "", 0, false
	}
	return encoded, revision, true
}

func writeRawSettingsRow(t *testing.T, db *Store, key, encoded string, revision uint64) {
	t.Helper()
	if _, err := db.db.Exec(`INSERT INTO settings(key,value_json,revision,updated_at) VALUES(?,?,?,1)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,revision=excluded.revision`,
		key, encoded, revision); err != nil {
		t.Fatal(err)
	}
}

func settingsWithAutoUpdate(enabled bool) usage.Settings {
	settings := usage.DefaultSettings()
	settings.CommunityPriceAutoUpdate = enabled
	settings.UpdatedAt = time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	return settings
}

func TestCompareAndSwapSettingsWritesCommunityAutoUpdateRow(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if err := db.CompareAndSwapSettings(ctx, 0, settingsWithAutoUpdate(false)); err != nil {
		t.Fatal(err)
	}
	encoded, _, ok := readSettingsRow(t, db, communityAutoUpdateSettingsKey)
	if !ok || encoded != "false" {
		t.Fatalf("flag row = %q, exists=%v", encoded, ok)
	}
	if err := db.CompareAndSwapSettings(ctx, 1, settingsWithAutoUpdate(true)); err != nil {
		t.Fatal(err)
	}
	if encoded, _, _ := readSettingsRow(t, db, communityAutoUpdateSettingsKey); encoded != "true" {
		t.Fatalf("flag row after second write = %q", encoded)
	}
	snapshot, err := db.LoadSettings(ctx)
	if err != nil || !snapshot.Settings.CommunityPriceAutoUpdate || snapshot.Revision != 2 {
		t.Fatalf("snapshot = %#v, %v", snapshot, err)
	}
}

func TestCompareAndSwapSettingsConflictWritesNeitherRow(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if err := db.CompareAndSwapSettings(ctx, 0, settingsWithAutoUpdate(true)); err != nil {
		t.Fatal(err)
	}
	before, _, _ := readSettingsRow(t, db, usageSettingsKey)
	err := db.CompareAndSwapSettings(ctx, 7, settingsWithAutoUpdate(false))
	if !errors.Is(err, ErrSettingsConflict) {
		t.Fatalf("stale revision err = %v", err)
	}
	after, revision, _ := readSettingsRow(t, db, usageSettingsKey)
	if after != before || revision != 1 {
		t.Fatalf("usage row changed on conflict: %q rev=%d", after, revision)
	}
	if flag, _, _ := readSettingsRow(t, db, communityAutoUpdateSettingsKey); flag != "true" {
		t.Fatalf("flag row changed on conflict: %q", flag)
	}
	// usage:updated 只随成功的写入发出一次,冲突不发。
	assertJournal(t, db, []string{"usage:updated"})
}

func TestLoadSettingsPrefersCommunityAutoUpdateRowOverLegacyField(t *testing.T) {
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey, `{"otelEnabled":true,"communityPriceAutoUpdate":false}`, 3)
	writeRawSettingsRow(t, db, communityAutoUpdateSettingsKey, `true`, 1)
	snapshot, err := db.LoadSettings(context.Background())
	if err != nil || !snapshot.Settings.CommunityPriceAutoUpdate {
		t.Fatalf("flag row must win over legacy field: %#v, %v", snapshot.Settings.CommunityPriceAutoUpdate, err)
	}
}

func TestLoadSettingsFallsBackToLegacyFieldThenDefault(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	writeRawSettingsRow(t, db, usageSettingsKey, `{"otelEnabled":true,"communityPriceAutoUpdate":false}`, 3)
	snapshot, err := db.LoadSettings(ctx)
	if err != nil || snapshot.Settings.CommunityPriceAutoUpdate {
		t.Fatalf("legacy false must be honored: %v, %v", snapshot.Settings.CommunityPriceAutoUpdate, err)
	}
	writeRawSettingsRow(t, db, usageSettingsKey, `{"otelEnabled":true}`, 4)
	snapshot, err = db.LoadSettings(ctx)
	if err != nil || !snapshot.Settings.CommunityPriceAutoUpdate {
		t.Fatalf("missing everywhere must default to true: %v, %v", snapshot.Settings.CommunityPriceAutoUpdate, err)
	}
}

func TestLoadSettingsIgnoresUndecodableCommunityAutoUpdateRow(t *testing.T) {
	db := openTestStore(t)
	writeRawSettingsRow(t, db, usageSettingsKey, `{"otelEnabled":true,"communityPriceAutoUpdate":false}`, 3)
	for _, bad := range []string{`null`, `"yes"`, `{`} {
		writeRawSettingsRow(t, db, communityAutoUpdateSettingsKey, bad, 1)
		snapshot, err := db.LoadSettings(context.Background())
		if err != nil || snapshot.Settings.CommunityPriceAutoUpdate {
			t.Fatalf("bad flag %q must fall back to legacy value: %v, %v", bad, snapshot.Settings.CommunityPriceAutoUpdate, err)
		}
	}
}

func TestCommunityAutoUpdateSurvivesLegacyRowUpgrade(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	writeRawSettingsRow(t, db, usageSettingsKey, `{"otelEnabled":true,"communityPriceAutoUpdate":false}`, 3)
	snapshot, err := db.LoadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Settings.ScanIntervalMinutes = 45
	if err := db.CompareAndSwapSettings(ctx, snapshot.Revision, snapshot.Settings); err != nil {
		t.Fatal(err)
	}
	reloaded, err := db.LoadSettings(ctx)
	if err != nil || reloaded.Settings.CommunityPriceAutoUpdate || reloaded.Settings.ScanIntervalMinutes != 45 {
		t.Fatalf("upgraded settings = %#v, %v", reloaded.Settings, err)
	}
	if flag, _, ok := readSettingsRow(t, db, communityAutoUpdateSettingsKey); !ok || flag != "false" {
		t.Fatalf("legacy value must move to flag row: %q, %v", flag, ok)
	}
}
