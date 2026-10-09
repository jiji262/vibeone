package bridge

import "cursor/internal/usage"

// UpdateUsageCommunityPrices 立即拉取一次 LiteLLM 社区价格表(设置 › 用量的「立即更新」)。
func (service *UsageService) UpdateUsageCommunityPrices() (usage.CommunityPriceUpdateResult, error) {
	return bridgeCall(service, service.mutationTimeout, service.client.UpdateCommunityPrices)
}
