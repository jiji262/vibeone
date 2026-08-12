//go:build !windows

package pricing

import (
	"context"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
)

func TestSecureCatalogReaderDoesNotFollowFinalSymlink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := appdata.UsagePriceCatalogPath()
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	server, _ := updateFixtureServer(t, signedFixture(payload))
	defer server.Close()
	updater, err := newUpdater(UpdateConfig{
		Client: server.Client(), ManifestURL: server.URL + "/release",
		CatalogPath: path, AllowTestHTTP: true,
	}, map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
		t.Fatal("catalog symlink was followed")
	}
	payload, err = os.ReadFile(outside)
	if err != nil || string(payload) != "outside" {
		t.Fatalf("outside target = %q, %v", payload, err)
	}
}

func TestSecureCatalogLockDoesNotFollowFinalSymlink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.lock")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, appdata.UsagePriceCatalogLockPath()); err != nil {
		t.Fatal(err)
	}
	storage := mustSecureCatalogStorage(t)
	if _, err := storage.Install(context.Background(), catalogCandidateForTest(t, "2026-08-10")); err == nil {
		t.Fatal("catalog lock symlink was followed")
	}
	payload, err := os.ReadFile(outside)
	if err != nil || string(payload) != "outside" {
		t.Fatalf("outside lock target = %q, %v", payload, err)
	}
}

func TestSecureCatalogLockIsOwnerOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	lockPath := appdata.UsagePriceCatalogLockPath()
	if err := os.WriteFile(lockPath, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockPath, 0o666); err != nil {
		t.Fatal(err)
	}
	storage := mustSecureCatalogStorage(t)
	if _, err := storage.Install(context.Background(), catalogCandidateForTest(t, "2026-08-10")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != appdata.UsageFileMode() {
		t.Fatalf("catalog lock mode = %o", got)
	}
}
