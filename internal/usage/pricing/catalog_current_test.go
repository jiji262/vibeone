package pricing

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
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

func TestCurrentCatalogStrictlyParsesInstalledCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte(`{"Version":"2026-08-10","entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := currentCatalogUpdater(t, path).CurrentCatalog(context.Background())
	if err == nil {
		t.Fatal("case-variant installed catalog field was accepted")
	}
}

func TestCurrentCatalogHonorsContextAndHardSizeLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, make([]byte, maxCatalogBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	updater := currentCatalogUpdater(t, path)
	if _, err := updater.CurrentCatalog(context.Background()); err == nil {
		t.Fatal("oversized installed catalog was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := updater.CurrentCatalog(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v", err)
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
