package pricing

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	// communityRefreshInterval:自动拉取每天最多一次。
	communityRefreshInterval = 24 * time.Hour
	// communityRetryInterval:失败后至少隔一小时再试,反复重启也不会连续请求。
	communityRetryInterval = time.Hour
)

// Refresh 拉取一次社区价格表。force=false 时未到期直接跳过;任一校验不过都保留现有副本。
// changed 只在内容(sha256)真的变了并已落盘时为 true。
func (fetcher *CommunityFetcher) Refresh(ctx context.Context, force bool) (changed bool, err error) {
	lock, err := fetcher.storage.lock(ctx)
	if err != nil {
		return false, fmt.Errorf("lock community prices: %w", err)
	}
	defer func() { err = errors.Join(err, lock.Release()) }()
	// 元数据坏了就当没有好副本;成功拉取后整份重写。
	meta, metaErr := fetcher.storage.readMeta()
	if metaErr != nil {
		meta = communityMeta{}
	}
	now := fetcher.now().UTC()
	if !force && !communityRefreshDue(meta, now) {
		return false, nil
	}
	meta.LastAttemptAt = now
	if err := fetcher.storage.writeMeta(meta); err != nil {
		return false, err
	}
	response, err := fetcher.download(ctx, fetcher.conditionalETag(meta))
	if err != nil {
		return false, err
	}
	return fetcher.apply(meta, response, now)
}

// conditionalETag 只在本地确有下载副本时带 If-None-Match,否则 304 会让我们一直拿不到副本。
func (fetcher *CommunityFetcher) conditionalETag(meta communityMeta) string {
	if meta.SHA256 == "" || !fetcher.storage.payloadExists() {
		return ""
	}
	return meta.ETag
}

func (fetcher *CommunityFetcher) apply(meta communityMeta, response communityResponse, now time.Time) (bool, error) {
	if response.notModified {
		meta.LastSuccessAt = now
		return false, fetcher.storage.writeMeta(meta)
	}
	table, report, err := ParseCommunityTable(response.payload)
	if err != nil {
		return false, tableRejected(fmt.Errorf("parse community prices: %w", err))
	}
	if err := ValidateCommunityReport(report, fetcher.baselineEntries(meta)); err != nil {
		return false, tableRejected(err)
	}
	meta.ETag, meta.LastSuccessAt = response.etag, now
	if table.SHA256 == meta.SHA256 && fetcher.storage.payloadExists() {
		return false, fetcher.storage.writeMeta(meta)
	}
	// 先换内容再换元数据:读方按元数据里的 sha256 核对内容,中途读到的只会是旧的一致状态。
	if err := fetcher.storage.writePayload(response.payload); err != nil {
		return false, err
	}
	meta.SHA256, meta.Entries = table.SHA256, table.Len()
	if err := fetcher.storage.writeMeta(meta); err != nil {
		return false, err
	}
	fetcher.remember(&table)
	return true, nil
}

// baselineEntries 是骤减校验的基准:有下载的好副本时用它,否则用内置副本。
func (fetcher *CommunityFetcher) baselineEntries(meta communityMeta) int {
	if meta.SHA256 != "" {
		return meta.Entries
	}
	bundled, err := bundledCommunityTable()
	if err != nil {
		return 0
	}
	return bundled.Len()
}

// communityRefreshDue:距上次尝试不足一小时、或距上次成功不足一天时不拉取;时钟回拨按到期处理。
func communityRefreshDue(meta communityMeta, now time.Time) bool {
	if withinWindow(meta.LastAttemptAt, now, communityRetryInterval) {
		return false
	}
	return !withinWindow(meta.LastSuccessAt, now, communityRefreshInterval)
}

func withinWindow(since, now time.Time, window time.Duration) bool {
	if since.IsZero() {
		return false
	}
	elapsed := now.Sub(since)
	return elapsed >= 0 && elapsed < window
}
