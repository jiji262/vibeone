package pricing

import (
	"context"
	"fmt"
	"time"

	"cursor/internal/logger"
)

// communityReloadInterval:下载副本读失败后隔这么久才重读,期间用内置副本,不反复读盘、刷日志;
// 一时的读失败(文件句柄耗尽、文件被占用)过后能自己恢复,成功拉取核对过副本也会立即清掉这个标记。
const communityReloadInterval = time.Hour

// CommunityStatus 是生效中的社区价格表;Bundled 为真时 FetchedAt 为零。
type CommunityStatus struct {
	Version   string    `json:"version"`
	SHA256    string    `json:"sha256"`
	Entries   int       `json:"entries"`
	FetchedAt time.Time `json:"fetchedAt"`
	Bundled   bool      `json:"bundled"`
}

// Current 返回生效的社区价格表:下载的好副本优先,没有或读不出时用内置副本。
// 解析结果按元数据里的 sha256 缓存,同一份内容只解析一次。只在 ctx 结束时返回错误。
func (fetcher *CommunityFetcher) Current(ctx context.Context) (*CommunityTable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	meta, err := fetcher.storage.readMeta()
	if err != nil || meta.SHA256 == "" {
		return fetcher.fallback(), nil
	}
	fetcher.mu.Lock()
	defer fetcher.mu.Unlock()
	if fetcher.cached != nil && fetcher.cached.SHA256 == meta.SHA256 {
		return fetcher.cached, nil
	}
	now := fetcher.now()
	if fetcher.failedSHA == meta.SHA256 && withinWindow(fetcher.failedAt, now, communityReloadInterval) {
		return fetcher.fallback(), nil
	}
	table, err := loadDownloadedCommunity(fetcher.storage, meta.SHA256)
	if err != nil {
		fetcher.failedSHA, fetcher.failedAt = meta.SHA256, now
		logger.Errorf("读取下载的社区价格表失败,改用内置副本: %v", err)
		return fetcher.fallback(), nil
	}
	fetcher.cached = table
	return table, nil
}

// fallback 返回内置副本;内置副本坏了只会是打包错误(TestBundledCommunity 钉着),此时只按精选表计价。
func (fetcher *CommunityFetcher) fallback() *CommunityTable {
	table, err := bundledCommunityTable()
	if err != nil {
		return nil
	}
	return table
}

// Status 报告当前生效的是下载副本还是内置副本。
func (fetcher *CommunityFetcher) Status(ctx context.Context) (CommunityStatus, error) {
	table, err := fetcher.Current(ctx)
	if err != nil || table == nil {
		return CommunityStatus{}, err
	}
	status := CommunityStatus{Version: table.Version, SHA256: table.SHA256, Entries: table.Len(), Bundled: true}
	meta, err := fetcher.storage.readMeta()
	if err == nil && meta.SHA256 != "" && meta.SHA256 == table.SHA256 {
		status.Bundled, status.FetchedAt = false, meta.LastSuccessAt
	}
	return status, nil
}

func (fetcher *CommunityFetcher) remember(table *CommunityTable) {
	fetcher.mu.Lock()
	fetcher.cached, fetcher.failedSHA = table, ""
	fetcher.mu.Unlock()
}

// forgetReadFailure 在拉取核对过本地副本与元数据一致后调用,让 Current 立即重读。
func (fetcher *CommunityFetcher) forgetReadFailure() {
	fetcher.mu.Lock()
	fetcher.failedSHA = ""
	fetcher.mu.Unlock()
}

func loadDownloadedCommunity(storage communityStorage, expected string) (*CommunityTable, error) {
	payload, err := storage.readVerifiedPayload(expected)
	if err != nil {
		return nil, err
	}
	table, report, err := ParseCommunityTable(payload)
	if err != nil {
		return nil, fmt.Errorf("parse community price copy: %w", err)
	}
	if err := ValidateCommunityReport(report, 0); err != nil {
		return nil, fmt.Errorf("community price copy: %w", err)
	}
	return &table, nil
}
