package appdata

import (
	"path/filepath"
	"testing"
)

func TestUsagePriceCatalogLockPathIsIndependent(t *testing.T) {
	lockPath := UsagePriceCatalogLockPath()
	if lockPath == UsagePriceCatalogPath() {
		t.Fatal("price catalog lock reuses the catalog data file")
	}
	if filepath.Dir(lockPath) != UsageDataRootPath() {
		t.Fatalf("price catalog lock directory = %q", filepath.Dir(lockPath))
	}
	if filepath.Base(lockPath) != "price-catalog.lock" {
		t.Fatalf("price catalog lock name = %q", filepath.Base(lockPath))
	}
}
