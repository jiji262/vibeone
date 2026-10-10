package pricing

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// 已安装表与 main 构建共用:装上之前要给设置一个机会,把候选表下 main 校验不过的别名挪走。
func beforeInstallUpdater(t *testing.T, path string, hook func(context.Context, Catalog) error) (*Updater, []byte) {
	t.Helper()
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	server, _ := updateFixtureServer(t, signedFixture(payload))
	t.Cleanup(server.Close)
	updater, err := newUpdater(UpdateConfig{
		Client: server.Client(), ManifestURL: server.URL + "/release", CatalogPath: path,
		AllowTestHTTP: true, allowTestFilesystem: true, BeforeInstall: hook,
		Now: func() time.Time { return testCatalogDate },
	}, map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatal(err)
	}
	return updater, payload
}

func TestCheckRunsBeforeInstallWithVerifiedCandidateBeforeInstalling(t *testing.T) {
	path := oldCatalogPath(t)
	var seen []string
	updater, payload := beforeInstallUpdater(t, path, func(_ context.Context, candidate Catalog) error {
		installed, _ := os.ReadFile(path)
		seen = append(seen, candidate.Version+"|"+string(installed))
		return nil
	})
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err != nil {
		t.Fatal(err)
	}
	if want := mustEmbeddedCatalog(t).Version + "|old-catalog"; len(seen) != 1 || seen[0] != want {
		t.Fatalf("before-install calls = %v, want [%s]", seen, want)
	}
	if installed, _ := os.ReadFile(path); string(installed) != string(payload) {
		t.Fatal("candidate was not installed after the hook succeeded")
	}
}

func TestCheckDoesNotInstallWhenBeforeInstallFails(t *testing.T) {
	path := oldCatalogPath(t)
	refused := errors.New("settings not ready")
	updater, _ := beforeInstallUpdater(t, path, func(context.Context, Catalog) error { return refused })
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); !errors.Is(err, refused) {
		t.Fatalf("check err = %v, want the hook's error", err)
	}
	assertOldCatalog(t, path)
}

// 别名与候选表不兼容时校验先拒,轮不到安装前回调。
func TestCheckSkipsBeforeInstallWhenCandidateIsRejected(t *testing.T) {
	path := oldCatalogPath(t)
	calls := 0
	updater, _ := beforeInstallUpdater(t, path, func(context.Context, Catalog) error { calls++; return nil })
	input := CheckInput{At: testCatalogDate, Aliases: map[string]string{"x": "no-such-model"}}
	if _, err := updater.Check(context.Background(), input); err == nil || calls != 0 {
		t.Fatalf("check err = %v, hook calls = %d", err, calls)
	}
	assertOldCatalog(t, path)
}

func TestReadInstalledCatalogReadsTheSharedInstallPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, exists, err := ReadInstalledCatalog(); exists || err != nil {
		t.Fatalf("missing install = %v, %v", exists, err)
	}
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := ReadInstalledCatalog(); exists || err != nil {
		t.Fatalf("missing install under an existing usage root = %v, %v", exists, err)
	}
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	if err := os.WriteFile(appdata.UsagePriceCatalogPath(), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, exists, err := ReadInstalledCatalog()
	if !exists || err != nil || catalog.Version != mustEmbeddedCatalog(t).Version {
		t.Fatalf("installed = %q, %v, %v", catalog.Version, exists, err)
	}
	if err := os.WriteFile(appdata.UsagePriceCatalogPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := ReadInstalledCatalog(); !exists || err == nil {
		t.Fatalf("unparsable install = %v, %v; want exists with an error", exists, err)
	}
	if filepath.Base(appdata.UsagePriceCatalogPath()) != secureCatalogRelative {
		t.Fatal("ReadInstalledCatalog must read the same file the updater installs")
	}
}
