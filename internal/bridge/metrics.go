package bridge

import (
	"cursor/internal/appdata"
	"cursor/internal/historymetrics"
)

// HomeMetricsSummary 定义用量统计摘要（全量累计 + 按日构成）。
type HomeMetricsSummary struct {
	ProviderCallsTotal int      `json:"providerCallsTotal"`
	TurnsTotal         int      `json:"turnsTotal"`
	ValidTurnsTotal    int      `json:"validTurnsTotal"`
	InvalidTurnsTotal  int      `json:"invalidTurnsTotal"`
	RequestTokensTotal int64    `json:"requestTokensTotal"`
	PromptTokensTotal  int64    `json:"promptTokensTotal"`
	CacheReadTokens    int64    `json:"cacheReadTokens"`
	CacheWriteTokens   int64    `json:"cacheWriteTokens"`
	CacheHitRate       *float64 `json:"cacheHitRate"`
	// UpdatedAt 是本机 usage.json 的写入时间，用量页据此标注数据新鲜度。
	UpdatedAt string `json:"updatedAt"`
	// Daily 按日期升序，用量页的时间段切换与每日构成图直接消费它。
	Daily []HomeMetricsDay `json:"daily"`
}

// HomeMetricsDay 是单日用量构成。
type HomeMetricsDay struct {
	Date               string   `json:"date"`
	ProviderCalls      int      `json:"providerCalls"`
	TurnsTotal         int      `json:"turnsTotal"`
	ValidTurnsTotal    int      `json:"validTurnsTotal"`
	InvalidTurnsTotal  int      `json:"invalidTurnsTotal"`
	InputTokens        int64    `json:"inputTokens"`
	OutputTokens       int64    `json:"outputTokens"`
	CacheReadTokens    int64    `json:"cacheReadTokens"`
	CacheWriteTokens   int64    `json:"cacheWriteTokens"`
	TotalTokens        int64    `json:"totalTokens"`
	PromptTokensTotal  int64    `json:"promptTokensTotal"`
	RequestTokensTotal int64    `json:"requestTokensTotal"`
	CacheHitRate       *float64 `json:"cacheHitRate"`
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
		UpdatedAt:          summary.UpdatedAt,
		Daily:              homeMetricsDays(summary.Daily),
	}, nil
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
		})
	}
	return result
}
