package historymetrics

type Summary struct {
	ProviderCallsTotal int           `json:"providerCallsTotal"`
	TurnsTotal         int           `json:"turnsTotal"`
	ValidTurnsTotal    int           `json:"validTurnsTotal"`
	InvalidTurnsTotal  int           `json:"invalidTurnsTotal"`
	RequestTokensTotal int64         `json:"requestTokensTotal"`
	PromptTokensTotal  int64         `json:"promptTokensTotal"`
	CacheReadTokens    int64         `json:"cacheReadTokens"`
	CacheWriteTokens   int64         `json:"cacheWriteTokens"`
	CacheHitRate       *float64      `json:"cacheHitRate"`
	Cache              CacheMetrics  `json:"cache"`
	RecentCache        CacheWindows  `json:"recentCache"`
	UpdatedAt          string        `json:"updatedAt"`
	Daily              []DayBucket   `json:"daily"`
	Models             []ModelBucket `json:"models"`
	RecentEvents       []EventRecord `json:"recentEvents"`
}

type CacheMetrics struct {
	ObservedCalls             int      `json:"observedCalls"`
	UnknownCalls              int      `json:"unknownCalls"`
	WriteObservedCalls        int      `json:"writeObservedCalls"`
	WriteUnknownCalls         int      `json:"writeUnknownCalls"`
	CompleteObservedCalls     int      `json:"completeObservedCalls"`
	ObservedInputTokens       int64    `json:"observedInputTokens"`
	ObservedCacheReadTokens   int64    `json:"observedCacheReadTokens"`
	CompleteInputTokens       int64    `json:"completeInputTokens"`
	CompleteCacheReadTokens   int64    `json:"completeCacheReadTokens"`
	CompleteCacheWriteTokens  int64    `json:"completeCacheWriteTokens"`
	UnknownPromptTokens       int64    `json:"unknownPromptTokens"`
	LegacyUnknownCalls        int      `json:"legacyUnknownCalls"`
	LegacyUnknownPromptTokens int64    `json:"legacyUnknownPromptTokens"`
	LegacyInputTokens         int64    `json:"legacyInputTokens"`
	LegacyCacheReadTokens     int64    `json:"legacyCacheReadTokens"`
	LegacyCacheWriteTokens    int64    `json:"legacyCacheWriteTokens"`
	HitRate                   *float64 `json:"hitRate"`
	HitRateWithWrite          *float64 `json:"hitRateWithWrite"`
	Coverage                  *float64 `json:"coverage"`
	WriteCoverage             *float64 `json:"writeCoverage"`
	CompleteCoverage          *float64 `json:"completeCoverage"`
	LegacyHitRate             *float64 `json:"legacyHitRate"`
}

type CacheWindow struct {
	ProviderCalls int          `json:"providerCalls"`
	Cache         CacheMetrics `json:"cache"`
}

type CacheWindows struct {
	Last24Hours CacheWindow `json:"last24Hours"`
	Last7Days   CacheWindow `json:"last7Days"`
	LastN       CacheWindow `json:"lastN"`
	LastNLimit  int         `json:"lastNLimit"`
}

// EventRecord 是一次上游调用的明细。
type EventRecord struct {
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

// ModelBucket 是按模型聚合的用量。
type ModelBucket struct {
	Model              string       `json:"model"`
	Provider           string       `json:"provider"`
	ProviderCalls      int          `json:"providerCalls"`
	InputTokens        int64        `json:"inputTokens"`
	OutputTokens       int64        `json:"outputTokens"`
	CacheReadTokens    int64        `json:"cacheReadTokens"`
	CacheWriteTokens   int64        `json:"cacheWriteTokens"`
	TotalTokens        int64        `json:"totalTokens"`
	PromptTokensTotal  int64        `json:"promptTokensTotal"`
	RequestTokensTotal int64        `json:"requestTokensTotal"`
	CacheHitRate       *float64     `json:"cacheHitRate"`
	Cache              CacheMetrics `json:"cache"`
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
	Cache              CacheMetrics  `json:"cache"`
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

func cacheHitRate(inputTokens int64, cacheReadTokens int64) *float64 {
	denominator := inputTokens + cacheReadTokens
	if denominator <= 0 {
		return nil
	}
	value := float64(cacheReadTokens) / float64(denominator)
	return &value
}

func cacheHitRateWithWrite(inputTokens int64, cacheReadTokens int64, cacheWriteTokens int64) *float64 {
	denominator := inputTokens + cacheReadTokens + cacheWriteTokens
	if denominator <= 0 {
		return nil
	}
	value := float64(cacheReadTokens) / float64(denominator)
	return &value
}

func coverageRate(observed int64, unknown int64) *float64 {
	denominator := observed + unknown
	if denominator <= 0 {
		return nil
	}
	value := float64(observed) / float64(denominator)
	return &value
}
