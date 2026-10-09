package app

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"cursor/internal/logger"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageruntime "cursor/internal/usage/runtime"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

// pricingCheckInterval 是检查社区价格表是否过期的周期;是否真的拉取由 Refresh 按「每天一次」判定。
const pricingCheckInterval = time.Hour

var (
	// startupRepriceScope:启动补价覆盖未定价、社区价与精选价被修正的行(与第 3 批的启动范围一致)。
	startupRepriceScope = usageruntime.RepriceScope{Corrections: true, Community: true}
	// communityRepriceScope:社区价格表内容变了以后,只重算社区价行与未定价行。
	communityRepriceScope = usageruntime.RepriceScope{Community: true}
	// catalogRepriceScope:手动「检查价格表」装上新精选表后,重算被修正的精选价行,连同社区价行与未定价行。
	catalogRepriceScope = usageruntime.RepriceScope{Corrections: true, Community: true}
)

type pricingMaintenanceInput struct {
	pricing   *usageruntime.Pricing
	store     *store.Store
	community *pricing.CommunityFetcher
	settings  *usageruntime.SettingsAdapter
}

// pricingMaintenanceHook 是定价后台工作的唯一属主:启动补价、社区价格表定时拉取、手动「立即更新」、
// 装上新精选表后的补价,都经同一个令牌串行执行;关停一开始就取消,Shutdown 在关停预算内等它们退出。
type pricingMaintenanceHook struct {
	reprice    func(context.Context, usageruntime.RepriceScope) (int, error)
	refresh    func(context.Context, bool) (bool, error)
	status     func(context.Context) (pricing.CommunityStatus, error)
	autoUpdate func(context.Context) (bool, error)
	firstDelay func() time.Duration
	after      func(time.Duration) <-chan time.Time
	now        func() time.Time

	token     chan struct{} // 串行令牌:拿到它才能拉取或补价
	requested chan struct{} // 有待补价的请求(容量 1,多次请求合并)
	mu        sync.Mutex
	pending   usageruntime.RepriceScope
	lifetime  context.Context
	stop      context.CancelFunc
	done      chan struct{}
}

func newPricingMaintenanceHook(input pricingMaintenanceInput) *pricingMaintenanceHook {
	hook := &pricingMaintenanceHook{
		reprice: func(ctx context.Context, scope usageruntime.RepriceScope) (int, error) {
			return input.pricing.RepriceStored(ctx, input.store, scope)
		},
		refresh: input.community.Refresh, status: input.community.Status,
		autoUpdate: func(ctx context.Context) (bool, error) {
			snapshot, err := input.settings.Load(ctx)
			return communityAutoUpdate(snapshot), err
		},
		// 首次检查加随机抖动,避免大量客户端在同一时刻请求。
		firstDelay: func() time.Duration { return rand.N(pricingCheckInterval) },
		after:      time.After, now: time.Now,
	}
	return hook.init()
}

func (hook *pricingMaintenanceHook) init() *pricingMaintenanceHook {
	hook.token = make(chan struct{}, 1)
	hook.token <- struct{}{}
	hook.requested = make(chan struct{}, 1)
	hook.lifetime, hook.stop = context.WithCancel(context.Background())
	return hook
}

// communityAutoUpdate 读设置里的开关;还没保存过设置时按默认值(打开)。
func communityAutoUpdate(snapshot usageService.SettingsSnapshot) bool {
	if !snapshot.Exists {
		return usage.DefaultCommunityPriceAutoUpdate
	}
	return snapshot.Settings.CommunityPriceAutoUpdate
}

func (hook *pricingMaintenanceHook) Start(context.Context) error {
	hook.done = make(chan struct{})
	go hook.run(hook.lifetime)
	return nil
}

func (hook *pricingMaintenanceHook) run(ctx context.Context) {
	defer close(hook.done)
	hook.serialized(ctx, func() {
		hook.repriceLogged(ctx, startupRepriceScope)
		hook.refreshIfDue(ctx)
	})
	wake := hook.after(hook.firstDelay())
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			hook.serialized(ctx, func() { hook.refreshIfDue(ctx) })
			wake = hook.after(pricingCheckInterval)
		case <-hook.requested:
			scope := hook.takePending()
			hook.serialized(ctx, func() { hook.repriceLogged(ctx, scope) })
		}
	}
}

// serialized 拿到串行令牌后执行 work;关停时放弃。后台工作排队等令牌,手动更新不排队(见 refreshNow)。
func (hook *pricingMaintenanceHook) serialized(ctx context.Context, work func()) {
	if hook.acquire(ctx) != nil {
		return
	}
	defer hook.release()
	work()
}

func (hook *pricingMaintenanceHook) acquire(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-hook.token:
		return nil
	}
}

func (hook *pricingMaintenanceHook) tryAcquire() bool {
	select {
	case <-hook.token:
		return true
	default:
		return false
	}
}

func (hook *pricingMaintenanceHook) release() { hook.token <- struct{}{} }

func (hook *pricingMaintenanceHook) refreshIfDue(ctx context.Context) {
	enabled, err := hook.autoUpdate(ctx)
	if err != nil || !enabled {
		if err != nil && ctx.Err() == nil {
			logger.Errorf("读取社区价格自动更新开关失败: %v", err)
		}
		return
	}
	changed, err := hook.refresh(ctx, false)
	if err != nil {
		if ctx.Err() == nil {
			logger.Errorf("社区价格表更新失败,保留现有副本: %v", err)
		}
		return
	}
	if changed {
		hook.repriceLogged(ctx, communityRepriceScope)
	}
}

func (hook *pricingMaintenanceHook) repriceLogged(ctx context.Context, scope usageruntime.RepriceScope) {
	count, err := hook.reprice(ctx, scope)
	if err != nil {
		// 关停叫停导致的取消是正常退出,不记成故障。
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			logger.Errorf("历史用量补价失败: %v", err)
		}
		return
	}
	if count > 0 {
		logger.Infof("历史用量补价完成 repriced=%d", count)
	}
}

// requestReprice 请后台循环补一次价;尚未处理的请求按字段取并集合并,不阻塞调用方。
func (hook *pricingMaintenanceHook) requestReprice(scope usageruntime.RepriceScope) {
	hook.mu.Lock()
	hook.pending.Corrections = hook.pending.Corrections || scope.Corrections
	hook.pending.Community = hook.pending.Community || scope.Community
	hook.mu.Unlock()
	select {
	case hook.requested <- struct{}{}:
	default:
	}
}

func (hook *pricingMaintenanceHook) takePending() usageruntime.RepriceScope {
	hook.mu.Lock()
	defer hook.mu.Unlock()
	scope := hook.pending
	hook.pending = usageruntime.RepriceScope{}
	return scope
}

// catalogInstalled 是手动「检查价格表」装上新精选表后的回调(经 catalogCheckReprice)。
func (hook *pricingMaintenanceHook) catalogInstalled() { hook.requestReprice(catalogRepriceScope) }

// PrepareShutdown 在关停一开始叫停补价与拉取,免得后面的关停步骤排在写锁后面。
func (hook *pricingMaintenanceHook) PrepareShutdown() { hook.stop() }

// Shutdown 叫停并在关停预算内等后台循环退出、手动更新放回令牌;owner 关库时不再有定价工作。
func (hook *pricingMaintenanceHook) Shutdown(ctx context.Context) error {
	hook.stop()
	return hook.waitIdle(ctx)
}

func (hook *pricingMaintenanceHook) waitIdle(ctx context.Context) error {
	if hook.done != nil {
		select {
		case <-hook.done:
		case <-ctx.Done():
			return nil
		}
	}
	if hook.acquire(ctx) == nil {
		hook.release()
	}
	return nil
}
