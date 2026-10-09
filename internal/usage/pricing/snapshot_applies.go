package pricing

// SnapshotEntryStillApplies 判断冻结在快照里的精选条目,在当前精选表里是否仍原样适用。
// 要求:有一条条目与它计费路由、规范模型名相同,费率与长上下文规则数值相同,
// 并且生效区间覆盖快照条目的整个区间。
// 不适用,说明当前表对那段时间做了价格修正(或改了生效区间),引用它的已定价调用需要重算。
func SnapshotEntryStillApplies(catalog Catalog, snapshotEntry Entry) bool {
	for _, entry := range catalog.Entries {
		if sameBillingRoute(entry, snapshotEntry) && sameRates(entry.Rates, snapshotEntry.Rates) &&
			sameLongContext(entry.LongContext, snapshotEntry.LongContext) && coversInterval(entry, snapshotEntry) {
			return true
		}
	}
	return false
}

func sameBillingRoute(entry, snapshot Entry) bool {
	return entry.Provider == snapshot.Provider && entry.BillingSurface == snapshot.BillingSurface &&
		matchesRoute(entry, snapshot.Region, snapshot.Tier) && entry.CanonicalModel == snapshot.CanonicalModel
}

// coversInterval:快照条目的 [EffectiveFrom, EffectiveTo) 整段落在 entry 的生效区间内。
func coversInterval(entry, snapshot Entry) bool {
	if snapshot.EffectiveFrom.Before(entry.EffectiveFrom) {
		return false
	}
	if entry.EffectiveTo == nil {
		return true
	}
	return snapshot.EffectiveTo != nil && !snapshot.EffectiveTo.After(*entry.EffectiveTo)
}

// sameRates 按 nano-USD 数值比较,"5" 与 "5.0" 视为同价。解析不了的一律视为不同:
// 拿不准就重算,而重算结果算不出价时保留原价。
func sameRates(left, right Rates) bool {
	leftTokens, rightTokens := ratePointers(left), ratePointers(right)
	for index := range leftTokens {
		if !sameRate(leftTokens[index], rightTokens[index], parseNanoRate) {
			return false
		}
	}
	return sameRate(left.Tool, right.Tool, parseNanoToolRate)
}

func sameRate(left, right *string, parse func(string) (int64, error)) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	leftValue, leftErr := parse(*left)
	rightValue, rightErr := parse(*right)
	return leftErr == nil && rightErr == nil && leftValue == rightValue
}

func sameLongContext(left, right *LongContextRule) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Scope == right.Scope && left.ThresholdTokens == right.ThresholdTokens &&
		left.Status == right.Status && sameMultiplier(left.InputMultiplier, right.InputMultiplier) &&
		sameMultiplier(left.OutputMultiplier, right.OutputMultiplier)
}

func sameMultiplier(left, right string) bool {
	leftValue, leftErr := parseMultiplier(left)
	rightValue, rightErr := parseMultiplier(right)
	return leftErr == nil && rightErr == nil && leftValue.Cmp(rightValue) == 0
}
