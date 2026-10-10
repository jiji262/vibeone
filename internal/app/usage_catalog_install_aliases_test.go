package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// installingCatalogStub 照 pricing.Updater.Check 的顺序:先跑安装前回调,再把候选表写到 main 与本分支共用的位置。
type installingCatalogStub struct {
	catalogCheckStub
	beforeInstall func(context.Context, pricing.Catalog) error
	payload       []byte
}

func (stub installingCatalogStub) Check(ctx context.Context, _ pricing.CheckInput) (pricing.UpdateResult, error) {
	candidate, err := pricing.ParseCatalog(stub.payload)
	if err != nil {
		return pricing.UpdateResult{}, err
	}
	if err := stub.beforeInstall(ctx, candidate); err != nil {
		return pricing.UpdateResult{}, err
	}
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		return pricing.UpdateResult{}, err
	}
	if err := os.WriteFile(appdata.UsagePriceCatalogPath(), stub.payload, 0o600); err != nil {
		return pricing.UpdateResult{}, err
	}
	return pricing.UpdateResult{CatalogVersion: candidate.Version, Updated: true}, nil
}

func publishedCatalogForApp(t *testing.T) []byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "usage", "pricing", "catalog", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("published catalog files = %v, %v", paths, err)
	}
	payload, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func usageRowAliases(t *testing.T, path string) map[string]string {
	t.Helper()
	var encoded string
	if err := openRawUsageDB(t, path).QueryRow(`SELECT value_json FROM settings WHERE key='usage'`).Scan(&encoded); err != nil {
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

// 没装表时 mine → claude-opus-5-5 内置表不认,只能放独立行;「检查价格表」装上认得它的新表后,
// 不等重启就挪回 usage 行——这之后切回 main,main 加载的正是新装的表,看得到也用得上这条别名。
func TestCatalogCheckMovesAliasesBackRightAfterInstall(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "usage.db")
	database, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	database.AwaitStartupMaintenance()
	settings := usage.DefaultSettings()
	settings.UpdatedAt = time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	settings.Pricing.ModelAliases = map[string]string{"mine": "claude-opus-5-5"}
	if err := database.CompareAndSwapSettings(ctx, 0, settings); err != nil {
		t.Fatal(err)
	}
	if row := usageRowAliases(t, path); len(row) != 0 {
		t.Fatalf("precondition: the embedded catalog refuses mine, usage row aliases = %v", row)
	}
	updater := installingCatalogStub{beforeInstall: usagePriceUpdateConfig(database, nil).BeforeInstall,
		payload: publishedCatalogForApp(t)}
	result, err := newCatalogCheckReprice(updater, database, func() {}).Check(ctx, pricing.CheckInput{})
	if err != nil || !result.Updated {
		t.Fatalf("check = %+v, %v", result, err)
	}
	if row := usageRowAliases(t, path); row["mine"] != "claude-opus-5-5" {
		t.Fatalf("usage row aliases right after install = %v, want mine", row)
	}
}

// 表已经装上了:重排别名失败只记日志,不让「检查价格表」报失败,补价照常请求。
func TestCatalogCheckIgnoresAliasRealignFailure(t *testing.T) {
	calls := 0
	checker := catalogCheckReprice{PricingUpdater: catalogCheckStub{result: pricing.UpdateResult{Updated: true}},
		onInstalled:     func() { calls++ },
		rewriteSettings: func(context.Context) (bool, error) { return false, errors.New("database is locked") }}
	result, err := checker.Check(context.Background(), pricing.CheckInput{})
	if err != nil || !result.Updated || calls != 1 {
		t.Fatalf("check = %+v, %v, onInstalled calls = %d", result, err, calls)
	}
}
