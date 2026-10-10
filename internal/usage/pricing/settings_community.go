package pricing

import "time"

const (
	// UnknownReasonNoPublicPrice:精选表与社区表都不认识这个模型名。
	UnknownReasonNoPublicPrice = "no_public_price"
	// UnknownReasonOther:精选表认识这个模型,但当前没有适用的价格(价格已下线等)。
	UnknownReasonOther = "other"
)

// CommunityModelUsage 是按社区价估算过的模型及其调用次数。
type CommunityModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Count    int64  `json:"count"`
}

// PriceMismatch 是精选价与社区价不一致的模型,只用于提示精选表可能过时,不影响计价。
type PriceMismatch struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	CatalogRates   Rates  `json:"catalogRates"`
	CommunityRates Rates  `json:"communityRates"`
}

// unknownModelReason 只在两路都不认识时报「无公开 API 价格」;社区表只在精选表不认识时才会被查,
// 所以进到未定价队列、又被精选表认识的模型,原因一律是「其他」。
func unknownModelReason(catalog Catalog, model UnknownModel) string {
	if catalog.KnowsModel(model.Provider, model.Model) {
		return UnknownReasonOther
	}
	return UnknownReasonNoPublicPrice
}

// priceMismatches 只比较精选表当前生效、且社区表在同一路由有条目的模型;每个模型只报一次。
func priceMismatches(catalog Catalog, community *CommunityTable, at time.Time) []PriceMismatch {
	result := make([]PriceMismatch, 0)
	if community == nil {
		return result
	}
	seen := make(map[string]struct{})
	for _, option := range currentModelOptions(catalog, at) {
		entry, found := community.Lookup(option.Provider, option.CanonicalModel)
		if !found || !sameCommunityRoute(entry, option) {
			continue
		}
		key := option.Provider + "\x00" + option.CanonicalModel
		if _, done := seen[key]; done {
			continue
		}
		seen[key] = struct{}{}
		if !sameTokenRates(option.Rates, entry.Rates) {
			result = append(result, PriceMismatch{Provider: option.Provider, Model: option.CanonicalModel,
				CatalogRates: cloneRates(option.Rates), CommunityRates: cloneRates(entry.Rates)})
		}
	}
	return result
}

func sameCommunityRoute(entry Entry, option OfficialModelOption) bool {
	return entry.BillingSurface == option.BillingSurface &&
		normalizedRegion(entry.Region) == option.Region && normalizedTier(entry.Tier) == option.Tier
}

// sameTokenRates 只比两边都有的 token 费率;按 nano-USD 精度比较,"5" 与 "5.000" 相等。
func sameTokenRates(curated, community Rates) bool {
	left, right := ratePointers(curated), ratePointers(community)
	for index := range left {
		if left[index] == nil || right[index] == nil {
			continue
		}
		leftNano, leftErr := parseNanoRate(*left[index])
		rightNano, rightErr := parseNanoRate(*right[index])
		if leftErr != nil || rightErr != nil || leftNano != rightNano {
			return false
		}
	}
	return true
}
