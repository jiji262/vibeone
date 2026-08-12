package appdata

import "path/filepath"

// UsagePriceCatalogLockPath returns the independent catalog transaction lock.
func UsagePriceCatalogLockPath() string {
	return filepath.Join(UsageDataRootPath(), "price-catalog.lock")
}
