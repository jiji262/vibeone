package pricing

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCurrentCatalogFallsBackToEmbeddedWhenNoInstallExists(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	catalog, err := updater.CurrentCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := LoadEmbedded()
	if err != nil || catalog.Version != embedded.Version {
		t.Fatalf("current=%q embedded=%q err=%v", catalog.Version, embedded.Version, err)
	}
}

// 已安装表不比版本就遮住内置表,随应用版本发布的新精选表永远不会生效。
// 版本号是 YYYY-MM-DD,按字符串比较即按日期比较,取较新者。
func TestCurrentCatalogPrefersNewerEmbeddedOverOlderInstall(t *testing.T) {
	embedded := mustEmbeddedCatalog(t)
	older := mustEmbeddedCatalog(t)
	older.Version = "2026-08-17"
	path := writeInstalledCatalog(t, mustCatalogJSON(t, older))
	catalog, err := currentCatalogUpdater(t, path).CurrentCatalog(context.Background())
	if err != nil || catalog.Version != embedded.Version {
		t.Fatalf("current = %q, %v; want embedded %q", catalog.Version, err, embedded.Version)
	}
}

func TestCurrentCatalogUsesNewerInstalledCatalog(t *testing.T) {
	newer := mustEmbeddedCatalog(t)
	newer.Version = "2099-01-01"
	path := writeInstalledCatalog(t, mustCatalogJSON(t, newer))
	catalog, err := currentCatalogUpdater(t, path).CurrentCatalog(context.Background())
	if err != nil || catalog.Version != "2099-01-01" {
		t.Fatalf("current = %q, %v; want installed 2099-01-01", catalog.Version, err)
	}
}

// 已安装表坏掉(字段非法、超出上限)时回退内置表,不让全部定价失败。
func TestCurrentCatalogFallsBackWhenInstalledCatalogIsCorrupt(t *testing.T) {
	embedded := mustEmbeddedCatalog(t)
	for name, payload := range map[string][]byte{
		"大小写变体字段": []byte(`{"Version":"2099-01-01","entries":[]}`),
		"超出大小上限":  make([]byte, maxCatalogBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			path := writeInstalledCatalog(t, payload)
			catalog, err := currentCatalogUpdater(t, path).CurrentCatalog(context.Background())
			if err != nil || catalog.Version != embedded.Version {
				t.Fatalf("current = %q, %v; want embedded %q", catalog.Version, err, embedded.Version)
			}
		})
	}
}

func TestCurrentCatalogHonorsContext(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := updater.CurrentCatalog(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v", err)
	}
}

// CurrentCatalog 每批摄入、每次查询都会调用;同一原因只记一次 app.log,原因变了再记。
func TestInstalledCatalogWarningLogsEachCauseOnce(t *testing.T) {
	var warning installedCatalogWarning
	first, second := errors.New("parse a"), errors.New("parse b")
	if !warning.report(first) || warning.report(first) || !warning.report(second) {
		t.Fatal("warning must log once per distinct cause")
	}
}

// 指纹(大小、修改时间)不变时第二次调用不读文件:把内容换成同样长度的非法字节并把修改时间拨回原值,
// 只要读了文件就会解析失败、回退内置表。修改时间一变就必须重读。
func TestCurrentCatalogCachesUntilInstalledFileChanges(t *testing.T) {
	newer := mustEmbeddedCatalog(t)
	newer.Version = "2099-01-01"
	payload := mustCatalogJSON(t, newer)
	path := writeInstalledCatalog(t, payload)
	updater := currentCatalogUpdater(t, path)
	ctx := context.Background()
	if first, err := updater.CurrentCatalog(ctx); err != nil || first.Version != "2099-01-01" {
		t.Fatalf("first = %q, %v", first.Version, err)
	}
	installed := statCatalogFixture(t, path)
	if err := os.WriteFile(path, bytes.Repeat([]byte(" "), len(payload)), 0o600); err != nil {
		t.Fatal(err)
	}
	setCatalogModTime(t, path, installed.ModTime())
	if second, err := updater.CurrentCatalog(ctx); err != nil || second.Version != "2099-01-01" {
		t.Fatalf("second call re-read an unchanged fingerprint: %q, %v", second.Version, err)
	}
	setCatalogModTime(t, path, installed.ModTime().Add(time.Second))
	embedded := mustEmbeddedCatalog(t)
	if third, err := updater.CurrentCatalog(ctx); err != nil || third.Version != embedded.Version {
		t.Fatalf("changed mtime was not re-read: %q, %v", third.Version, err)
	}
}

// 缓存命中也要返回独立副本:调用方改了命中时拿到的返回值,不能污染下一次调用。
// 第一次调用填缓存,第二次命中,改第二次的返回值,第三次必须不受影响。
func TestCurrentCatalogReturnsIndependentCopies(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	ctx := context.Background()
	if _, err := updater.CurrentCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	hit, err := updater.CurrentCatalog(ctx)
	if err != nil || len(hit.Entries) == 0 || hit.Entries[0].Rates.Input == nil {
		t.Fatalf("hit = %#v, %v", hit.Entries, err)
	}
	original := *hit.Entries[0].Rates.Input
	*hit.Entries[0].Rates.Input = "999"
	hit.Entries[0].CanonicalModel = "poisoned"
	next, err := updater.CurrentCatalog(ctx)
	if err != nil || *next.Entries[0].Rates.Input != original || next.Entries[0].CanonicalModel == "poisoned" {
		t.Fatalf("cached catalog was mutated through a returned copy: %#v, %v", next.Entries[0], err)
	}
}

// 「检查价格表」装上新表后立即生效:安装路径显式作废缓存,不依赖文件指纹恰好变化。
// 新旧两份字节数相同,装完把修改时间拨回去,只有显式作废能让下一次调用读到新表。
func TestCheckInstallInvalidatesCurrentCatalogCache(t *testing.T) {
	older, newer := mustEmbeddedCatalog(t), mustEmbeddedCatalog(t)
	older.Version, newer.Version = "2099-01-02", "2099-01-03"
	oldPayload, newPayload := mustCatalogJSON(t, older), mustCatalogJSON(t, newer)
	if len(oldPayload) != len(newPayload) {
		t.Fatalf("fixture sizes differ: %d vs %d", len(oldPayload), len(newPayload))
	}
	path := writeInstalledCatalog(t, oldPayload)
	server, _ := updateFixtureServer(t, signedFixture(newPayload))
	defer server.Close()
	updater := testUpdater(t, testUpdaterInput{server: server, path: path})
	ctx := context.Background()
	if catalog, err := updater.CurrentCatalog(ctx); err != nil || catalog.Version != "2099-01-02" {
		t.Fatalf("before check = %q, %v", catalog.Version, err)
	}
	before := statCatalogFixture(t, path)
	if result, err := updater.Check(ctx, CheckInput{At: testCatalogDate}); err != nil || !result.Updated {
		t.Fatalf("check = %#v, %v", result, err)
	}
	setCatalogModTime(t, path, before.ModTime())
	if catalog, err := updater.CurrentCatalog(ctx); err != nil || catalog.Version != "2099-01-03" {
		t.Fatalf("after check = %q, %v", catalog.Version, err)
	}
}

func statCatalogFixture(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func setCatalogModTime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func currentCatalogUpdater(t *testing.T, path string) *Updater {
	t.Helper()
	updater, err := newUpdater(UpdateConfig{
		ManifestURL: "http://127.0.0.1/manifest", CatalogPath: path,
		AllowTestHTTP: true, allowTestFilesystem: true,
	}, embeddedTrustedKeys())
	if err != nil {
		t.Fatal(err)
	}
	return updater
}
