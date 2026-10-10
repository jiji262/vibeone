package runtime

import (
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// repriceSelectorFor 给出与精选表升级判定无关的范围:未定价的行每次都重试;Community 再带上
// 按社区价算过的行。精选价被修正的快照与经别名定价的 (快照, 模型名) 由 repriceSelector 在
// Corrections 分支里补上,这里不碰,免得两处各拼一份范围、改一处漏一处。
func repriceSelectorFor(scope RepriceScope) usage.RepriceSelector {
	selector := usage.RepriceSelector{Unpriced: true}
	if scope.Community {
		selector.Sources = []string{string(pricing.CostSourceCommunity)}
	}
	return selector
}

// repriceKeeps 判定一条重算结果要不要写回:
//   - 仍算不出价的不写,保留原状(社区表里消失的模型保留旧价,拿不准不删);
//   - 原来没定价、现在定出价的写;
//   - 金额、口径、来源、快照都没变的不写,免得每次启动改写全部行、白白重建桶;
//   - 社区价行只看金额与口径:社区价快照 ID 带整份原表的 sha256,上游几乎每天都改
//     与本机无关的条目,只换快照就写回,等于每天改写全部社区价行、重建桶、堆积快照;
//   - 精选价行只换了快照(条目被拆段、金额不变)的写一次,换过之后不再被修正判定选中。
func repriceKeeps(original, repriced usage.NetworkAttempt) bool {
	if !repriced.CostCovered || repriced.CostMicroUSD == nil {
		return false
	}
	return !original.CostCovered || original.CostMicroUSD == nil || !sameFrozenPrice(original, repriced)
}

func sameFrozenPrice(original, repriced usage.NetworkAttempt) bool {
	if *original.CostMicroUSD != *repriced.CostMicroUSD || original.CostFormula != repriced.CostFormula ||
		original.CostSource != repriced.CostSource {
		return false
	}
	return original.CostSource == string(pricing.CostSourceCommunity) ||
		original.PricingSnapshotID == repriced.PricingSnapshotID
}
