package runtime

import (
	"context"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

const repriceListPageSize = 2000

// RepriceStore 是历史补价需要的最小持久化边界。
type RepriceStore interface {
	ListRepriceCandidates(ctx context.Context, selector usage.RepriceSelector, afterID string, limit int) ([]usage.NetworkAttempt, error)
	ListReferencedPricingSnapshots(ctx context.Context) ([]usage.PricingSnapshot, error)
	ListPricedSnapshotModels(ctx context.Context) ([]usage.SnapshotModel, error)
	ApplyRepricedAttempts(ctx context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error)
}

// RepriceScope 决定本轮补价范围;未定价的行总在范围内。
type RepriceScope struct {
	// Corrections 同时重算「冻结时引用的精选条目已被当前精选表修正」的已定价行,
	// 以及经用户别名定价、而当前精选表已收录为官方模型的已定价行。
	Corrections bool
	// Community 把按社区价算过的行(cost_source=litellm)纳入重算:启动时与社区表内容变化后都要带上。
	Community bool
}

type repricePage struct {
	sources  pricing.Sources
	aliases  map[string]string
	attempts []usage.NetworkAttempt
}

// RepriceStored 用当前目录重算历史 attempts,逐页提交。
// 摄入冻结价策略让引擎和目录升级只影响新数据,存量行靠这条启动自愈路径追平。它与摄入侧
// 使用完全相同的 priceAttempt 逻辑,口径一致。新结果算不出精确价的行保持原状:
// 未定价的仍未定价,已定价的保留原价。
func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error) {
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return 0, err
	}
	selector, err := repriceSelector(ctx, repo, sources.Catalog, scope)
	if err != nil {
		return 0, err
	}
	aliases := adapter.currentAliases()
	total := 0
	for afterID := ""; ; {
		page, err := repo.ListRepriceCandidates(ctx, selector, afterID, repriceListPageSize)
		if err != nil {
			return total, err
		}
		applied, err := applyRepricePage(ctx, repo, repricePage{sources: sources, aliases: aliases, attempts: page})
		total += applied
		if err != nil || len(page) < repriceListPageSize {
			return total, err
		}
		afterID = page[len(page)-1].ID
	}
}

// repriceSelector 先由 repriceSelectorFor 给出未定价与社区价两类范围,Corrections 时再补上
// 精选价被修正的快照与经别名定价、模型已被收录的 (快照, 模型名)。
func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog,
	scope RepriceScope) (usage.RepriceSelector, error) {
	selector := repriceSelectorFor(scope)
	if !scope.Corrections {
		return selector, nil
	}
	snapshots, err := repo.ListReferencedPricingSnapshots(ctx)
	if err != nil {
		return usage.RepriceSelector{}, err
	}
	selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots)
	models, err := repo.ListPricedSnapshotModels(ctx)
	if err != nil {
		return usage.RepriceSelector{}, err
	}
	selector.SnapshotModels = supersededAliasModels(catalog, snapshots, models)
	return selector, nil
}

func applyRepricePage(ctx context.Context, repo RepriceStore, page repricePage) (int, error) {
	var updated []usage.NetworkAttempt
	snapshots := map[string]usage.PricingSnapshot{}
	for index := range page.attempts {
		attempt := page.attempts[index]
		snapshot, found, err := priceAttempt(page.sources, page.aliases, &attempt)
		if err != nil {
			return 0, err
		}
		// 写回规则见 repriceKeeps:算不出价的不写(拿不准不覆盖),什么都没变的也不写。
		if !repriceKeeps(page.attempts[index], attempt) {
			continue
		}
		updated = append(updated, attempt)
		if found {
			snapshots[snapshot.ID] = snapshot
		}
	}
	if len(updated) == 0 {
		return 0, nil
	}
	return repo.ApplyRepricedAttempts(ctx, updated, sortedPricingSnapshots(snapshots))
}

var _ RepriceStore = (*store.Store)(nil)
