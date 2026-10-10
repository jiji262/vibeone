package runtime

import (
	"context"
	"errors"
	"math"
	"sync"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

// CatalogRuntime owns the current authenticated catalog and its manual updater.
type CatalogRuntime interface {
	CurrentCatalog(context.Context) (pricing.Catalog, error)
	// CurrentCommunity 返回社区价表,nil 表示只按精选表计价。只在 ctx 结束时
	// 返回错误;读取失败由实现自行降级(回退内置副本并记 app.log)。
	CurrentCommunity(context.Context) (*pricing.CommunityTable, error)
	// CommunityStatus 报告社区价格表副本状态(下载副本或内置副本),只给设置页展示用。
	CommunityStatus(context.Context) (pricing.CommunityStatus, error)
	Check(context.Context, pricing.CheckInput) (pricing.UpdateResult, error)
}

// Pricing adapts the catalog package to service and store pricing boundaries.
type Pricing struct {
	runtime CatalogRuntime
	mu      sync.RWMutex
	aliases map[string]string
}

type currentPricingProjector struct {
	sources pricing.Sources
	aliases map[string]string
}

func NewPricing(runtime CatalogRuntime) (*Pricing, error) {
	if runtime == nil {
		return nil, errors.New("usage pricing runtime is required")
	}
	return &Pricing{runtime: runtime, aliases: make(map[string]string)}, nil
}

func (adapter *Pricing) Project(ctx context.Context, input pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error) {
	if err := contextError(ctx); err != nil {
		return pricing.PricingSettingsView{}, err
	}
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return pricing.PricingSettingsView{}, err
	}
	if input.CommunityStatus, err = adapter.runtime.CommunityStatus(ctx); err != nil {
		return pricing.PricingSettingsView{}, err
	}
	input.Aliases, input.StoredAliases = copyAliases(input.Aliases), copyAliases(input.StoredAliases)
	input.UnknownModels = append([]pricing.UnknownModel(nil), input.UnknownModels...)
	input.CommunityModels = append([]pricing.CommunityModelUsage(nil), input.CommunityModels...)
	view, err := pricing.BuildPricingSettingsViewFromSources(sources, input)
	if err != nil {
		return pricing.PricingSettingsView{}, err
	}
	return view, nil
}

func (adapter *Pricing) ProjectRoot(ctx context.Context, input pricing.SettingsProjectionInput) (usage.PricingSettingsView, error) {
	view, err := adapter.Project(ctx, input)
	if err != nil {
		return usage.PricingSettingsView{}, err
	}
	return pricing.ToUsagePricingSettingsView(view), nil
}

func (adapter *Pricing) Check(ctx context.Context, input pricing.CheckInput) (pricing.UpdateResult, error) {
	if err := contextError(ctx); err != nil {
		return pricing.UpdateResult{}, err
	}
	input.Aliases = copyAliases(input.Aliases)
	return adapter.runtime.Check(ctx, input)
}

func (adapter *Pricing) ProjectAttempt(ctx context.Context, attempt usage.NetworkAttempt) (*int64, bool, error) {
	if err := contextError(ctx); err != nil {
		return nil, false, err
	}
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return nil, false, err
	}
	return projectCatalogAttempt(ctx, sources, adapter.currentAliases(), attempt)
}

// PrepareCurrent compiles one immutable projector for a single current-price query.
func (adapter *Pricing) PrepareCurrent(ctx context.Context) (store.PriceProjector, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return nil, err
	}
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	return &currentPricingProjector{sources: sources, aliases: adapter.currentAliases()}, nil
}

func (projector *currentPricingProjector) ProjectAttempt(ctx context.Context,
	attempt usage.NetworkAttempt) (*int64, bool, error) {
	return projectCatalogAttempt(ctx, projector.sources, projector.aliases, attempt)
}

// currentSources 一次取齐精选表与社区表;社区表为 nil 时只按精选表计价。
func (adapter *Pricing) currentSources(ctx context.Context) (pricing.Sources, error) {
	catalog, err := adapter.runtime.CurrentCatalog(ctx)
	if err != nil {
		return pricing.Sources{}, err
	}
	community, err := adapter.runtime.CurrentCommunity(ctx)
	if err != nil {
		return pricing.Sources{}, err
	}
	return pricing.Sources{Catalog: catalog, Community: community}, nil
}

func projectCatalogAttempt(ctx context.Context, sources pricing.Sources, aliases map[string]string,
	attempt usage.NetworkAttempt) (*int64, bool, error) {
	if err := contextError(ctx); err != nil {
		return nil, false, err
	}
	input := pricingAttempt(attempt)
	resolution, found := pricing.ResolveWithSources(sources, pricingResolveInput(input, aliases))
	if !found {
		return nil, false, nil
	}
	result := pricing.EstimateResolved(sources, resolution, input)
	return cloneInt64(result.CostMicroUSD), result.Coverage, nil
}

func pricingResolveInput(input pricing.Attempt, aliases map[string]string) pricing.ResolveInput {
	return pricing.ResolveInput{
		Provider: input.Provider, BillingSurface: input.BillingSurface, Region: input.Region,
		Tier: input.Tier, Model: input.Model, At: input.At, Aliases: aliases,
	}
}

func pricingAttempt(attempt usage.NetworkAttempt) pricing.Attempt {
	return pricing.Attempt{
		Provider: attempt.Provider, BillingSurface: attempt.BillingSurface, Region: attempt.Region,
		Tier: attempt.Tier, Model: attempt.Model, At: attempt.StartedAt.UTC(), Usage: pricing.TokenBreakdown{
			InputNonCached: cloneInt64(attempt.TokenUsage.InputNonCached), CacheRead: cloneInt64(attempt.TokenUsage.InputCacheRead),
			CacheWrite: cloneInt64(attempt.TokenUsage.InputCacheWrite), CacheWrite5m: cloneInt64(attempt.TokenUsage.InputCacheWrite5m),
			CacheWrite1h: cloneInt64(attempt.TokenUsage.InputCacheWrite1h), OutputNonReasoning: cloneInt64(attempt.TokenUsage.OutputNonReasoning),
			OutputReasoning: cloneInt64(attempt.TokenUsage.OutputReasoning),
		}, ToolCalls: attempt.ToolCalls, UnclassifiedCacheWriteTokens: cloneInt64(attempt.TokenUsage.InputCacheWriteUnknown),
		Context: pricing.LongContextDimensions{RequestInputTokens: requestInputTotal(attempt.TokenUsage)},
	}
}

func requestInputTotal(tokens usage.TokenUsage) *int64 {
	// ValidateTokenUsage 规定 generic 与 TTL 两种 cache-write 表示互斥,所以未使用的
	// 那一侧是「不适用」而非「未知」。此前一律要求五个分量非 nil,只报 generic 的
	// OpenAI 源永远算不出请求输入总量,长上下文规则整片判成 dimension_missing。
	values := []*int64{tokens.InputNonCached, tokens.InputCacheRead}
	if tokens.InputCacheWrite != nil {
		values = append(values, tokens.InputCacheWrite)
	} else {
		values = append(values, tokens.InputCacheWrite5m, tokens.InputCacheWrite1h)
	}
	var total int64
	for _, value := range values {
		if value == nil || *value < 0 || total > math.MaxInt64-*value {
			return nil
		}
		total += *value
	}
	if value := tokens.InputCacheWriteUnknown; value != nil {
		if *value < 0 || total > math.MaxInt64-*value {
			return nil
		}
		total += *value
	}
	return &total
}

func (adapter *Pricing) setAliases(aliases map[string]string) {
	adapter.mu.Lock()
	adapter.aliases = copyAliases(aliases)
	adapter.mu.Unlock()
}

func (adapter *Pricing) PublishModelAliases(aliases map[string]string) {
	adapter.setAliases(aliases)
}

func (adapter *Pricing) currentAliases() map[string]string {
	adapter.mu.RLock()
	defer adapter.mu.RUnlock()
	return copyAliases(adapter.aliases)
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage context is required")
	}
	return ctx.Err()
}

func copyAliases(values map[string]string) map[string]string {
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

var _ usageService.PricingUpdater = (*Pricing)(nil)
var _ CatalogRuntime = (*pricing.Updater)(nil)
var _ store.CurrentPriceProjector = (*Pricing)(nil)
