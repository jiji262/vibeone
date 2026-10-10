package app

import (
	"context"
	"errors"

	"cursor/internal/logger"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

// UpdateCommunityPrices 是「立即更新」:与自动拉取共用 Refresh 和令牌;内容变了就请后台补价,
// 不在调用方的超时里等补价跑完。
func (hook *pricingMaintenanceHook) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	if err := hook.lifetime.Err(); err != nil {
		return usage.CommunityPriceUpdateResult{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopWatch := context.AfterFunc(hook.lifetime, cancel)
	defer stopWatch()
	changed, err := hook.refreshNow(ctx)
	if err != nil {
		return usage.CommunityPriceUpdateResult{}, err
	}
	if changed {
		hook.requestReprice(communityRepriceScope)
	}
	status, err := hook.status(ctx)
	if err != nil {
		return usage.CommunityPriceUpdateResult{}, err
	}
	return usage.CommunityPriceUpdateResult{CheckedAt: hook.now().UTC(), Updated: changed,
		Version: status.Version, Entries: status.Entries}, nil
}

// refreshNow 不排队:令牌被启动补价或自动拉取占着时立即报「正在更新」,
// 免得手动请求在 30 秒的调用预算里干等后台工作。
func (hook *pricingMaintenanceHook) refreshNow(ctx context.Context) (bool, error) {
	if !hook.tryAcquire() {
		return false, usageService.ErrCommunityPricesBusy
	}
	defer hook.release()
	changed, err := hook.refresh(ctx, true)
	if err != nil {
		return false, communityUpdateError(err)
	}
	return changed, nil
}

// communityUpdateError 把拉取失败归成界面能直接显示的两句,真实原因写 app.log;
// 取消原样返回;锁、磁盘这类内部错误也原样返回,由 service 统一报「操作失败」并记日志。
func communityUpdateError(err error) error {
	var public error
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, pricing.ErrCommunityTableRejected):
		public = usageService.ErrCommunityPricesRejected
	case errors.Is(err, pricing.ErrCommunityFetchFailed):
		public = usageService.ErrCommunityPricesUnreachable
	default:
		return err
	}
	logger.Errorf("社区价格表手动更新失败: %v", err)
	return public
}

// catalogCheckReprice 包住设置服务用的 PricingUpdater:手动「检查价格表」装上新精选表后,
// 先按新装的表重排别名,再请定价维护 hook 在后台补价(与其他定价工作串行),不在用户的请求里等它跑完。
type catalogCheckReprice struct {
	usageService.PricingUpdater
	onInstalled     func()
	rewriteSettings func(context.Context) (bool, error)
}

func newCatalogCheckReprice(updater usageService.PricingUpdater, database *store.Store,
	onInstalled func()) catalogCheckReprice {
	return catalogCheckReprice{PricingUpdater: updater, onInstalled: onInstalled,
		rewriteSettings: database.RewriteLegacySettingsRow}
}

func (checker catalogCheckReprice) Check(ctx context.Context, input pricing.CheckInput) (pricing.UpdateResult, error) {
	result, err := checker.PricingUpdater.Check(ctx, input)
	if err == nil && result.Updated {
		checker.realignAliases(ctx)
		checker.onInstalled()
	}
	return result, err
}

// realignAliases 在设置服务的设置锁里执行(Check 由 CheckPriceCatalogUpdate 持锁调用)。安装前改写要求
// 「main 现在加载的表与候选表都放行」,新表认得、旧表不认的别名留在独立行;装上之后 main 只加载新表,
// 这里按它挪回 usage 行,不等下次启动——否则这期间切回 main 看不到它们。表已经装上,失败只记日志。
func (checker catalogCheckReprice) realignAliases(ctx context.Context) {
	if _, err := checker.rewriteSettings(ctx); err != nil {
		logger.Errorf("装上新价格表后按它重排模型别名失败,下次启动再试: %v", err)
	}
}
