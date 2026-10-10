package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// 「检查价格表」装的文件 main 构建也会加载。安装前回调没接上,装上新表后 usage 行里还留着 main 在新表下
// 校验不过的别名(这里是 main 上配的 claude-opus-5-5 → claude-opus-4-8),切回 main 设置页就打不开。
func TestUsagePriceUpdateConfigPreparesSettingsBeforeInstall(t *testing.T) {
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
		`{"otelEnabled":true,"pricing":{"modelAliases":{"claude-opus-5-5":"claude-opus-4-8"}}}`); err != nil {
		t.Fatal(err)
	}
	config := usagePriceUpdateConfig(database, nil)
	if config.CatalogPath != appdata.UsagePriceCatalogPath() || config.BeforeInstall == nil {
		t.Fatalf("update config = %+v; the install hook must be wired", config)
	}
	candidate, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.BeforeInstall(ctx, candidate); err != nil {
		t.Fatal(err)
	}
	var encoded string
	if err := raw.QueryRow(`SELECT value_json FROM settings WHERE key='usage'`).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encoded, "claude-opus-5-5") {
		t.Fatalf("usage row still carries an alias the candidate catalog refuses: %s", encoded)
	}
}
