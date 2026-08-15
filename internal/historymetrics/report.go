package historymetrics

type Summary struct {
	ProviderCallsTotal int      `json:"providerCallsTotal"`
	TurnsTotal         int      `json:"turnsTotal"`
	ValidTurnsTotal    int      `json:"validTurnsTotal"`
	InvalidTurnsTotal  int      `json:"invalidTurnsTotal"`
	RequestTokensTotal int64    `json:"requestTokensTotal"`
	PromptTokensTotal  int64    `json:"promptTokensTotal"`
	CacheReadTokens    int64    `json:"cacheReadTokens"`
	CacheWriteTokens   int64    `json:"cacheWriteTokens"`
	CacheHitRate       *float64 `json:"cacheHitRate"`
	// UpdatedAt 是 usage.json 自带的写入时间（RFC3339），界面用来标注数据新鲜度。
	UpdatedAt string `json:"updatedAt"`
	// Daily 按日期升序，用量页的时间段切换 / 每日构成图 / 环比都基于它。
	Daily []DayBucket `json:"daily"`
	// Models 按 token 从多到少；schema 3 起才记录，更早的请求没有模型归属。
	Models []ModelBucket `json:"models"`
	// RecentEvents 是最近的上游调用明细，按时间倒序。
	RecentEvents []EventRecord `json:"recentEvents"`
}

// EventRecord 是一次上游调用的明细。
type EventRecord struct {
	At               string `json:"at"`
	Model            string `json:"model"`
	Provider         string `json:"provider"`
	InputTokens      int64  `json:"inputTokens"`
	OutputTokens     int64  `json:"outputTokens"`
	CacheReadTokens  int64  `json:"cacheReadTokens"`
	CacheWriteTokens int64  `json:"cacheWriteTokens"`
	TotalTokens      int64  `json:"totalTokens"`
}

// ModelBucket 是按模型聚合的用量。
type ModelBucket struct {
	Model              string   `json:"model"`
	Provider           string   `json:"provider"`
	ProviderCalls      int      `json:"providerCalls"`
	InputTokens        int64    `json:"inputTokens"`
	OutputTokens       int64    `json:"outputTokens"`
	CacheReadTokens    int64    `json:"cacheReadTokens"`
	CacheWriteTokens   int64    `json:"cacheWriteTokens"`
	TotalTokens        int64    `json:"totalTokens"`
	PromptTokensTotal  int64    `json:"promptTokensTotal"`
	RequestTokensTotal int64    `json:"requestTokensTotal"`
	CacheHitRate       *float64 `json:"cacheHitRate"`
}

// DayBucket 是 usage.json 里的单日用量桶。
type DayBucket struct {
	Date               string        `json:"date"`
	ProviderCalls      int           `json:"providerCalls"`
	TurnsTotal         int           `json:"turnsTotal"`
	ValidTurnsTotal    int           `json:"validTurnsTotal"`
	InvalidTurnsTotal  int           `json:"invalidTurnsTotal"`
	InputTokens        int64         `json:"inputTokens"`
	OutputTokens       int64         `json:"outputTokens"`
	CacheReadTokens    int64         `json:"cacheReadTokens"`
	CacheWriteTokens   int64         `json:"cacheWriteTokens"`
	TotalTokens        int64         `json:"totalTokens"`
	PromptTokensTotal  int64         `json:"promptTokensTotal"`
	RequestTokensTotal int64         `json:"requestTokensTotal"`
	CacheHitRate       *float64      `json:"cacheHitRate"`
	Models             []ModelBucket `json:"models"`
}

type Totals struct {
	InputTokens        int64
	OutputTokens       int64
	CacheReadTokens    int64
	CacheWriteTokens   int64
	PromptTokensTotal  int64
	RequestTokensTotal int64
}

func cacheHitRateFromTotals(totals Totals) *float64 {
	inputCacheTokensTotal := totals.CacheReadTokens + totals.InputTokens
	if inputCacheTokensTotal <= 0 {
		return nil
	}
	value := float64(totals.CacheReadTokens) / float64(inputCacheTokensTotal)
	return &value
}
