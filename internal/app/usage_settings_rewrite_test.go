package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"cursor/internal/usage/store"
)

// earlyBranchSettingsRow 是本分支早期开发版写出的设置行:开关在顶层,pricing 里带读时投影。
// main 构建严格解码这一行,读到 communityPriceAutoUpdate / count / communityTable 就整份拒绝。
const earlyBranchSettingsRow = `{"sources":{"claudeCode":{"enabled":true},"codex":{"enabled":true}},"otelEnabled":true,` +
	`"scanIntervalMinutes":30,"backfillDays":90,"communityPriceAutoUpdate":false,"updatedAt":"2026-10-05T00:00:00Z",` +
	`"pricing":{"catalogVersion":"2026-10-01","modelAliases":{"alias":"gpt-6"},` +
	`"unknownModels":[{"provider":"x","model":"y","count":3,"reason":"no_public_price"}],` +
	`"communityTable":{"sha256":"abc","entries":9,"autoUpdate":false}}}`

// 用户装上新版本、不改任何设置就切回 main:启动路径本身必须把旧行改成 main 认得的形态。
func TestBuildUsageCollectionRewritesLegacySettingsRow(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "usage.db")
	database, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	database.AwaitStartupMaintenance()
	raw := openRawUsageDB(t, path)
	if _, err := raw.Exec(`INSERT INTO settings(key,value_json,revision,updated_at) VALUES('usage',?,2,1)`,
		earlyBranchSettingsRow); err != nil {
		t.Fatal(err)
	}
	adapters, err := buildUsageAgentAdapters(database, store.NewBlobStore())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := buildUsageCollection(usageCollectionInput{ctx: ctx, database: database,
		blobs: store.NewBlobStore(), pricing: adapters.pricing, ingest: adapters.ingest}); err != nil {
		t.Fatal(err)
	}
	assertSettingsRowHasOnlyMainKeys(t, raw)
	var flag string
	if err := raw.QueryRow(`SELECT value_json FROM settings WHERE key='usage.communityPriceAutoUpdate'`).Scan(&flag); err != nil || flag != "false" {
		t.Fatalf("auto-update flag row = %q, %v", flag, err)
	}
}

func openRawUsageDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return raw
}

// assertSettingsRowHasOnlyMainKeys 只核对顶层与 pricing 两层;逐层的 main 白名单核对在 store 包的测试里。
func assertSettingsRowHasOnlyMainKeys(t *testing.T, raw *sql.DB) {
	t.Helper()
	var encoded string
	if err := raw.QueryRow(`SELECT value_json FROM settings WHERE key='usage'`).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Pricing map[string]json.RawMessage `json:"pricing"`
	}
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(encoded), &top) != nil || json.Unmarshal([]byte(encoded), &row) != nil {
		t.Fatalf("settings row is not JSON: %s", encoded)
	}
	mainTop := map[string]bool{"sources": true, "otelEnabled": true, "scanIntervalMinutes": true,
		"backfillDays": true, "updatedAt": true, "pricing": true}
	for key := range top {
		if !mainTop[key] {
			t.Fatalf("startup left key %q that main rejects: %s", key, encoded)
		}
	}
	for key := range row.Pricing {
		if key != "modelAliases" {
			t.Fatalf("startup left pricing key %q in the settings row: %s", key, encoded)
		}
	}
}
