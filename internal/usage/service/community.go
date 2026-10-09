package service

import (
	"context"
	"errors"

	"cursor/internal/usage"
)

// ErrCommunityPricesUnavailable 表示本运行时没有社区价格表的属主。
var ErrCommunityPricesUnavailable = errors.New("community price updater is unavailable")

// 「立即更新」可以原样告诉用户的三种失败;真实原因由属主写 app.log。
var (
	ErrCommunityPricesUnreachable = errors.New("无法连接社区价格表")
	ErrCommunityPricesRejected    = errors.New("社区价格表未通过校验，已保留上次的副本")
	ErrCommunityPricesBusy        = errors.New("社区价格表正在更新")
)

var communityPricePublicErrors = []error{ErrCommunityPricesUnreachable, ErrCommunityPricesRejected, ErrCommunityPricesBusy}

// communityPricePublicError 找出可以原样显示的那一句;不是这三种时返回 nil。
func communityPricePublicError(err error) error {
	for _, public := range communityPricePublicErrors {
		if errors.Is(err, public) {
			return public
		}
	}
	return nil
}

// UpdateCommunityPrices 立即拉取一次 LiteLLM 社区价格表;内容变了由属主在后台补价。
func (service *Service) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	return withMutation(service, ctx, "update community prices",
		func(operationContext context.Context) (usage.CommunityPriceUpdateResult, error) {
			if service.community == nil {
				return usage.CommunityPriceUpdateResult{}, ErrCommunityPricesUnavailable
			}
			result, err := service.community.UpdateCommunityPrices(operationContext)
			result.CheckedAt = result.CheckedAt.UTC()
			return result, err
		})
}
