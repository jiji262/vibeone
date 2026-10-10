package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/pricing"
)

// 被本版本隐藏的别名照样落盘(见 settings_hidden_alias_integration_test.go),但本分支「检查价格表」
// 装上新表之后,main 加载的就是那份已安装表:它把 claude-opus-5-5 收录成官方模型,这条别名留在
// main 读的 usage 行里,切回 main 后设置页、OTel 开关、保存设置全部报错。

func installPublishedCatalog(t *testing.T) pricing.Catalog {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "pricing", "catalog", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("published catalog files = %v, %v", paths, err)
	}
	payload, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appdata.UsagePriceCatalogPath(), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := pricing.ParseCatalog(payload)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func rawUsageRowAliases(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var encoded string
	if err := raw.QueryRow(`SELECT value_json FROM settings WHERE key='usage'`).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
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

func TestHiddenAliasStaysOutOfMainRowOnceNewCatalogIsInstalled(t *testing.T) {
	installed := installPublishedCatalog(t)
	path := filepath.Join(t.TempDir(), "usage.db")
	service, db := newRealCatalogSettingsServiceAt(t, path)
	seedAliases(t, db, map[string]string{hiddenAliasKey: "claude-opus-4-8", "keep": "claude-opus-4-8"})
	if _, err := service.SetOTelEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	row := rawUsageRowAliases(t, path)
	// main 加载已安装表,用同一个校验函数在当前时刻校验 usage 行里的别名。
	if err := pricing.ValidateAliasesAgainstCatalog(installed, time.Now().UTC(), row); err != nil {
		t.Fatalf("main with the installed catalog rejects the usage row %v: %v", row, err)
	}
	want := map[string]string{hiddenAliasKey: "claude-opus-4-8", "keep": "claude-opus-4-8"}
	if got := storedAliases(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored aliases = %v, want %v (the hidden alias must still be kept)", got, want)
	}
}
