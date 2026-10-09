package appdata

import "path/filepath"

// UsageCommunityPricePath 是下载的 LiteLLM 社区价格表副本。
func UsageCommunityPricePath() string {
	return filepath.Join(UsageDataRootPath(), "community-prices.json")
}

// UsageCommunityPriceMetaPath 记录社区价格表的 ETag、拉取时间、sha256 与条目数。
func UsageCommunityPriceMetaPath() string {
	return filepath.Join(UsageDataRootPath(), "community-prices.meta.json")
}

// UsageCommunityPriceLockPath 是社区价格表独立的事务锁,与精选表安装锁互不阻塞。
func UsageCommunityPriceLockPath() string {
	return filepath.Join(UsageDataRootPath(), "community-prices.lock")
}
