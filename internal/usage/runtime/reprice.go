package runtime

import (
	"context"

	"cursor/internal/usage"
)

const repriceListPageSize = 2000

// RepriceStore 是历史补价需要的最小持久化边界。
type RepriceStore interface {
	ListUnpricedAttempts(ctx context.Context, afterID string, limit int) ([]usage.NetworkAttempt, error)
	ApplyRepricedAttempts(ctx context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error)
}

// RepriceStored 用当前目录给历史上未定价的 attempts 补价。
// 摄入冻结价策略让引擎/目录升级只影响新数据——存量的 canonical_usage_unknown
// 行(真机曾积压两万条 anthropic attempts)由这条启动自愈路径追平,与摄入侧
// 使用完全相同的 priceAttempt 逻辑,口径保证一致。仍算不出价的行保持原状。
func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore) (int, error) {
	catalog, err := adapter.runtime.CurrentCatalog(ctx)
	if err != nil {
		return 0, err
	}
	aliases := adapter.currentAliases()
	var updated []usage.NetworkAttempt
	snapshots := map[string]usage.PricingSnapshot{}
	for afterID := ""; ; {
		page, err := repo.ListUnpricedAttempts(ctx, afterID, repriceListPageSize)
		if err != nil {
			return 0, err
		}
		for index := range page {
			attempt := page[index]
			snapshot, found, err := priceAttempt(catalog, aliases, &attempt)
			if err != nil {
				return 0, err
			}
			if !attempt.CostCovered || attempt.CostMicroUSD == nil {
				continue
			}
			updated = append(updated, attempt)
			if found {
				snapshots[snapshot.ID] = snapshot
			}
		}
		if len(page) < repriceListPageSize {
			break
		}
		afterID = page[len(page)-1].ID
	}
	if len(updated) == 0 {
		return 0, nil
	}
	return repo.ApplyRepricedAttempts(ctx, updated, sortedPricingSnapshots(snapshots))
}
