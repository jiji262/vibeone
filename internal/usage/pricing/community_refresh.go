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
// changed 只在落盘的副本真的被换掉时为 true:内容(sha256)变了,或重写了与元数据不符的本地副本
// (此前 Current 用的是内置副本,需要补价)。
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

// conditionalETag 只在本地副本与元数据一致时带 If-None-Match:副本缺失或损坏时,304 会让它一直修不好。
func (fetcher *CommunityFetcher) conditionalETag(meta communityMeta) string {
	if !fetcher.storage.payloadMatches(meta.SHA256) {
		return ""
	}
	return meta.ETag
}

func (fetcher *CommunityFetcher) apply(meta communityMeta, response communityResponse, now time.Time) (bool, error) {
	if response.notModified {
		// 只有带了 If-None-Match 才会收到 304,而 conditionalETag 只在副本核对一致时才带。
		meta.LastSuccessAt = now
		return false, fetcher.keepVerifiedCopy(meta)
	}
	table, report, err := ParseCommunityTable(response.payload)
	if err != nil {
		return false, tableRejected(fmt.Errorf("parse community prices: %w", err))
	}
	if err := ValidateCommunityReport(report, fetcher.baselineEntries(meta)); err != nil {
		return false, tableRejected(err)
	}
	meta.ETag, meta.LastSuccessAt = response.etag, now
	if table.SHA256 == meta.SHA256 && fetcher.storage.payloadMatches(table.SHA256) {
		return false, fetcher.keepVerifiedCopy(meta)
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

// keepVerifiedCopy:本地副本已核对与上游一致,只更新元数据,并清掉读失败标记让 Current 重读。
func (fetcher *CommunityFetcher) keepVerifiedCopy(meta communityMeta) error {
	if err := fetcher.storage.writeMeta(meta); err != nil {
		return err
	}
	fetcher.forgetReadFailure()
	return nil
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
