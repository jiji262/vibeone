package bridge

import (
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// UpdateUsageCommunityPrices 立即拉取一次 LiteLLM 社区价格表(设置 › 用量的「立即更新」)。
func (service *UsageService) UpdateUsageCommunityPrices() (usage.CommunityPriceUpdateResult, error) {
	return bridgeCall(service, service.mutationTimeout, service.client.UpdateCommunityPrices)
}

// GetUsageCommunityPriceNotice 返回内置社区价副本的 MIT 声明,供设置 › 用量显示。
// 声明是嵌在本进程里的静态文本,不经用量 agent,agent 不可用时照样拿得到。
func (service *UsageService) GetUsageCommunityPriceNotice() string {
	return pricing.CommunityNotice()
}
