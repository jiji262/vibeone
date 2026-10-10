package pricing

// CostSource 标记一次定价用的价格表,原样落进 attempt 的 cost_source。
type CostSource string

const (
	CostSourceNone      CostSource = ""
	CostSourceCatalog   CostSource = "catalog"
	CostSourceCommunity CostSource = "litellm"
	// CommunityRulePrefix 加在社区价结果的 Rule 前,排错时一眼看出这是近似价。
	CommunityRulePrefix = "litellm+"

	ruleModelUnpriced = "model_unpriced"
)

// Sources 是一次定价可用的全部价格表;Community 为 nil 时只按精选表计价。
type Sources struct {
	Catalog   Catalog
	Community *CommunityTable
}

// Resolution 是唯一查找入口的结果。摄入、补价、current 投影、未定价队列都走它,
// 冻结进 attempt 的快照 ID 与写入的快照因此指向同一条目。
type Resolution struct {
	Entry        Entry
	Source       CostSource
	Version      string
	Extrapolated bool
	snapshotID   string
}

// ResolveWithSources 依次查:精选表(精确 / 外推)→ 用户别名 → 社区表。
// 社区表只给精选表完全不认识的模型兜底;精选表认识但落在价格空档时宁可不定价。
func ResolveWithSources(sources Sources, input ResolveInput) (Resolution, bool) {
	if match, found := resolveCurated(sources.Catalog, input); found {
		return Resolution{Entry: match.Entry, Source: CostSourceCatalog,
			Version: sources.Catalog.Version, Extrapolated: match.Extrapolated}, true
	}
	if !communityEligible(sources, input) {
		return Resolution{}, false
	}
	entry, snapshotID, found := sources.Community.lookup(input.Provider, input.Model)
	if !found || entry.BillingSurface != input.BillingSurface || !matchesRoute(entry, input.Region, input.Tier) {
		return Resolution{}, false
	}
	return Resolution{Entry: entry, Source: CostSourceCommunity,
		Version: sources.Community.Version, snapshotID: snapshotID}, true
}

// communityEligible:精选表认识该模型名(含价格空档),或用户已为它配了别名时,不拿社区价顶替。
func communityEligible(sources Sources, input ResolveInput) bool {
	if sources.Community == nil || sources.Catalog.KnowsModel(input.Provider, input.Model) {
		return false
	}
	_, aliased := aliasTarget(input.Aliases, input.Model)
	return !aliased
}

// resolveCurated 与 Batch 1 的 ResolveModel 逐行等价:LookupEffective 内部已按
// NormalizeModelID 比较模型名(matchesLookupRoute),这里不再重复归一化。
func resolveCurated(catalog Catalog, input ResolveInput) (Match, bool) {
	lookup := LookupInput{Provider: input.Provider, BillingSurface: input.BillingSurface,
		Model: input.Model, Region: input.Region, Tier: input.Tier, At: input.At}
	if match, found := catalog.LookupEffective(lookup); found {
		return match, true
	}
	target, found := aliasTarget(input.Aliases, input.Model)
	if !found {
		return Match{}, false
	}
	lookup.Model = target
	return catalog.LookupEffective(lookup)
}

// EstimateResolved 按已解析的条目计价;精选与社区两路共用同一套计算。
func EstimateResolved(sources Sources, resolution Resolution, attempt Attempt) Result {
	if resolution.Source == CostSourceNone {
		return Result{CatalogVersion: sources.Catalog.Version, Confidence: ConfidenceUnknown, Rule: ruleModelUnpriced}
	}
	result := Result{Confidence: ConfidenceUnknown}
	setProvenance(&result, resolution)
	entry := resolution.Entry
	attempt = canonicalizeUsageShape(entry, attempt)
	if rule := rejectionRule(entry, attempt); rule != "" {
		result.Rule = rule
		return result
	}
	factors, rule, known := multipliers(entry, attempt.Context)
	result.Rule = rule
	if !known {
		return result
	}
	priced := priceKnownAttempt(pricedAttempt{result: result, entry: entry, attempt: attempt, factors: factors})
	return estimateAssumptions{
		extrapolatedPrice:  resolution.Extrapolated,
		assumedBaseContext: rule == ruleLongContextAssumedBase,
		communityPrice:     resolution.Source == CostSourceCommunity,
	}.apply(priced)
}

// rejectionRule 返回拒算原因;空串表示可以继续计价。判定顺序与改造前的 Estimate 一致
// (hasOfficialRate 只看条目,放在 canonicalizeUsageShape 之后结果不变)。
func rejectionRule(entry Entry, attempt Attempt) string {
	switch {
	case !hasOfficialRate(entry.Rates):
		return "rate_unavailable"
	case !validUsage(attempt):
		return "invalid_token_usage"
	case !validLongContextDimensions(attempt.Context):
		return "invalid_long_context_dimension"
	case !requiredUsageKnown(entry, attempt):
		return "canonical_usage_unknown"
	case !toolUsagePriced(entry.Rates.Tool, attempt.ToolCalls):
		return "rate_unavailable"
	}
	return ""
}

func setProvenance(result *Result, resolution Resolution) {
	entry := resolution.Entry
	result.CatalogVersion = resolution.Version
	result.Source = resolution.Source
	result.PricingSnapshotID = resolution.snapshotID
	if result.PricingSnapshotID == "" {
		result.PricingSnapshotID = snapshotIDFor(resolution.Version, entry)
	}
	result.CanonicalModel = entry.CanonicalModel
	result.Family = entry.Family
	result.SourceURL = entry.SourceURL
	result.Rule = "base"
}
