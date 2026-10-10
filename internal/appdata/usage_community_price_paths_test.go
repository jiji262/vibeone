package appdata

import (
	"path/filepath"
	"testing"
)

// 社区价格表、元数据与锁各占一个文件,都在 usage 根下,且不与精选表的文件或锁重名。
func TestUsageCommunityPricePathsAreIndependentUnderUsageRoot(t *testing.T) {
	want := map[string]string{
		UsageCommunityPricePath():     "community-prices.json",
		UsageCommunityPriceMetaPath(): "community-prices.meta.json",
		UsageCommunityPriceLockPath(): "community-prices.lock",
	}
	if len(want) != 3 {
		t.Fatalf("community price paths collide: %v", want)
	}
	for path, name := range want {
		if filepath.Dir(path) != UsageDataRootPath() || filepath.Base(path) != name {
			t.Errorf("path = %q, want %s under %s", path, name, UsageDataRootPath())
		}
		if path == UsagePriceCatalogPath() || path == UsagePriceCatalogLockPath() {
			t.Errorf("community price path %q collides with the curated catalog", path)
		}
	}
}
