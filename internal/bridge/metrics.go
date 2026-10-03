package bridge

import (
	"cursor/internal/appdata"
	"cursor/internal/historymetrics"
)

// HomeMetricsSummary 定义用量统计摘要（全量累计 + 按日构成）。
type HomeMetricsSummary struct {
	ProviderCallsTotal int                     `json:"providerCallsTotal"`
	TurnsTotal         int                     `json:"turnsTotal"`
	ValidTurnsTotal    int                     `json:"validTurnsTotal"`
	InvalidTurnsTotal  int                     `json:"invalidTurnsTotal"`
	RequestTokensTotal int64                   `json:"requestTokensTotal"`
	PromptTokensTotal  int64                   `json:"promptTokensTotal"`
	CacheReadTokens    int64                   `json:"cacheReadTokens"`
	CacheWriteTokens   int64                   `json:"cacheWriteTokens"`
	CacheHitRate       *float64                `json:"cacheHitRate"`
	Cache              HomeMetricsCache        `json:"cache"`
	RecentCache        HomeMetricsCacheWindows `json:"recentCache"`
	// UpdatedAt 是本机 usage.json 的写入时间，用量页据此标注数据新鲜度。
	UpdatedAt string `json:"updatedAt"`
	// Daily 按日期升序，用量页的时间段切换与每日构成图直接消费它。
	Daily []HomeMetricsDay `json:"daily"`
	// Models 按 token 从多到少；只覆盖记录了模型归属之后的请求。
	Models []HomeMetricsModel `json:"models"`
	// RecentEvents 是最近的上游调用明细，按时间倒序，最多 200 条。
	RecentEvents []HomeMetricsEvent `json:"recentEvents"`
}

type HomeMetricsCache = historymetrics.CacheMetrics
type HomeMetricsCacheWindow = historymetrics.CacheWindow
type HomeMetricsCacheWindows = historymetrics.CacheWindows

// HomeMetricsEvent 是一次上游调用的明细。
type HomeMetricsEvent struct {
	At                      string `json:"at"`
	Model                   string `json:"model"`
	Provider                string `json:"provider"`
	ResolvedChannelID       string `json:"resolvedChannelID"`
	ResolvedModelID         string `json:"resolvedModelID"`
	Endpoint                string `json:"endpoint"`
	RequestPath             string `json:"requestPath"`
	CacheDomainID           string `json:"cacheDomainID"`
	CacheRouteID            string `json:"cacheRouteID"`
	CachePolicy             string `json:"cachePolicy"`
	CanonicalBodyHash       string `json:"canonicalBodyHash"`
	StableFrontierHash      string `json:"stableFrontierHash"`
	StableFrontierPath      string `json:"stableFrontierPath"`
	CacheResetReason        string `json:"cacheResetReason"`
	InputTokens             int64  `json:"inputTokens"`
	OutputTokens            int64  `json:"outputTokens"`
	CacheReadTokens         int64  `json:"cacheReadTokens"`
	CacheWriteTokens        int64  `json:"cacheWriteTokens"`
	TotalTokens             int64  `json:"totalTokens"`
	CacheReadPresent        bool   `json:"cacheReadPresent"`
	CacheWritePresent       bool   `json:"cacheWritePresent"`
	LegacyUnknown           bool   `json:"legacyUnknown"`
	BreakpointCount         int    `json:"breakpointCount"`
	ExpectedCacheRead       bool   `json:"expectedCacheRead"`
	ActualCacheRead         bool   `json:"actualCacheRead"`
	PreviousFrontierMatched bool   `json:"previousFrontierMatched"`
}

// HomeMetricsModel 是按模型聚合的用量。
type HomeMetricsModel struct {
	Model              string           `json:"model"`
	Provider           string           `json:"provider"`
	ProviderCalls      int              `json:"providerCalls"`
	InputTokens        int64            `json:"inputTokens"`
	OutputTokens       int64            `json:"outputTokens"`
	CacheReadTokens    int64            `json:"cacheReadTokens"`
	CacheWriteTokens   int64            `json:"cacheWriteTokens"`
	TotalTokens        int64            `json:"totalTokens"`
	PromptTokensTotal  int64            `json:"promptTokensTotal"`
	RequestTokensTotal int64            `json:"requestTokensTotal"`
	CacheHitRate       *float64         `json:"cacheHitRate"`
	Cache              HomeMetricsCache `json:"cache"`
}

// HomeMetricsDay 是单日用量构成。
type HomeMetricsDay struct {
	Date               string             `json:"date"`
	ProviderCalls      int                `json:"providerCalls"`
	TurnsTotal         int                `json:"turnsTotal"`
	ValidTurnsTotal    int                `json:"validTurnsTotal"`
	InvalidTurnsTotal  int                `json:"invalidTurnsTotal"`
	InputTokens        int64              `json:"inputTokens"`
	OutputTokens       int64              `json:"outputTokens"`
	CacheReadTokens    int64              `json:"cacheReadTokens"`
	CacheWriteTokens   int64              `json:"cacheWriteTokens"`
	TotalTokens        int64              `json:"totalTokens"`
	PromptTokensTotal  int64              `json:"promptTokensTotal"`
	RequestTokensTotal int64              `json:"requestTokensTotal"`
	CacheHitRate       *float64           `json:"cacheHitRate"`
	Cache              HomeMetricsCache   `json:"cache"`
	Models             []HomeMetricsModel `json:"models"`
}

// MetricsService 定义首页统计相关的 Wails service。
type MetricsService struct{}

// NewMetricsService 创建首页统计 service。
func NewMetricsService() *MetricsService {
	return &MetricsService{}
}

// GetHomeMetricsSummary 返回首页展示的全量历史统计摘要。
func (service *MetricsService) GetHomeMetricsSummary() (HomeMetricsSummary, error) {
	if err := appdata.EnsureAssistantHome(); err != nil {
		return HomeMetricsSummary{}, err
	}

	summary, err := historymetrics.LoadUsageSummary(appdata.UsageFilePath())
	if err != nil {
		return HomeMetricsSummary{}, err
	}
	return HomeMetricsSummary{
		ProviderCallsTotal: summary.ProviderCallsTotal,
		TurnsTotal:         summary.TurnsTotal,
		ValidTurnsTotal:    summary.ValidTurnsTotal,
		InvalidTurnsTotal:  summary.InvalidTurnsTotal,
		RequestTokensTotal: summary.RequestTokensTotal,
		PromptTokensTotal:  summary.PromptTokensTotal,
		CacheReadTokens:    summary.CacheReadTokens,
		CacheWriteTokens:   summary.CacheWriteTokens,
		CacheHitRate:       summary.CacheHitRate,
		Cache:              summary.Cache,
		RecentCache:        summary.RecentCache,
		UpdatedAt:          summary.UpdatedAt,
		Daily:              homeMetricsDays(summary.Daily),
		Models:             homeMetricsModels(summary.Models),
		RecentEvents:       homeMetricsEvents(summary.RecentEvents),
	}, nil
}

func homeMetricsEvents(events []historymetrics.EventRecord) []HomeMetricsEvent {
	if len(events) == 0 {
		return nil
	}
	result := make([]HomeMetricsEvent, 0, len(events))
	for _, event := range events {
		result = append(result, HomeMetricsEvent{
			At:                      event.At,
			Model:                   event.Model,
			Provider:                event.Provider,
			ResolvedChannelID:       event.ResolvedChannelID,
			ResolvedModelID:         event.ResolvedModelID,
			Endpoint:                event.Endpoint,
			RequestPath:             event.RequestPath,
			CacheDomainID:           event.CacheDomainID,
			CacheRouteID:            event.CacheRouteID,
			CachePolicy:             event.CachePolicy,
			CanonicalBodyHash:       event.CanonicalBodyHash,
			StableFrontierHash:      event.StableFrontierHash,
			StableFrontierPath:      event.StableFrontierPath,
			CacheResetReason:        event.CacheResetReason,
			InputTokens:             event.InputTokens,
			OutputTokens:            event.OutputTokens,
			CacheReadTokens:         event.CacheReadTokens,
			CacheWriteTokens:        event.CacheWriteTokens,
			TotalTokens:             event.TotalTokens,
			CacheReadPresent:        event.CacheReadPresent,
			CacheWritePresent:       event.CacheWritePresent,
			LegacyUnknown:           event.LegacyUnknown,
			BreakpointCount:         event.BreakpointCount,
			ExpectedCacheRead:       event.ExpectedCacheRead,
			ActualCacheRead:         event.ActualCacheRead,
			PreviousFrontierMatched: event.PreviousFrontierMatched,
		})
	}
	return result
}

func homeMetricsModels(models []historymetrics.ModelBucket) []HomeMetricsModel {
	if len(models) == 0 {
		return nil
	}
	result := make([]HomeMetricsModel, 0, len(models))
	for _, model := range models {
		result = append(result, HomeMetricsModel{
			Model:              model.Model,
			Provider:           model.Provider,
			ProviderCalls:      model.ProviderCalls,
			InputTokens:        model.InputTokens,
			OutputTokens:       model.OutputTokens,
			CacheReadTokens:    model.CacheReadTokens,
			CacheWriteTokens:   model.CacheWriteTokens,
			TotalTokens:        model.TotalTokens,
			PromptTokensTotal:  model.PromptTokensTotal,
			RequestTokensTotal: model.RequestTokensTotal,
			CacheHitRate:       model.CacheHitRate,
			Cache:              model.Cache,
		})
	}
	return result
}

func homeMetricsDays(days []historymetrics.DayBucket) []HomeMetricsDay {
	if len(days) == 0 {
		return nil
	}
	result := make([]HomeMetricsDay, 0, len(days))
	for _, day := range days {
		result = append(result, HomeMetricsDay{
			Date:               day.Date,
			ProviderCalls:      day.ProviderCalls,
			TurnsTotal:         day.TurnsTotal,
			ValidTurnsTotal:    day.ValidTurnsTotal,
			InvalidTurnsTotal:  day.InvalidTurnsTotal,
			InputTokens:        day.InputTokens,
			OutputTokens:       day.OutputTokens,
			CacheReadTokens:    day.CacheReadTokens,
			CacheWriteTokens:   day.CacheWriteTokens,
			TotalTokens:        day.TotalTokens,
			PromptTokensTotal:  day.PromptTokensTotal,
			RequestTokensTotal: day.RequestTokensTotal,
			CacheHitRate:       day.CacheHitRate,
			Cache:              day.Cache,
			Models:             homeMetricsModels(day.Models),
		})
	}
	return result
}
