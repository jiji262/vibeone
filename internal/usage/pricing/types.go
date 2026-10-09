package pricing

import (
	"fmt"
	"time"
)

// Confidence describes whether an estimate is exact, bounded, or unknown.
type Confidence string

const (
	ConfidenceExact Confidence = "exact"
	ConfidenceLower Confidence = "lower"
	// ConfidenceApproximate:金额算出来了,但用到了目录之外的假设(按最早已知价
	// 外推 / 长上下文维度按未超阈值),既不是精确值,也不是 Lower 那样的单侧界。
	ConfidenceApproximate Confidence = "approximate"
	ConfidenceUnknown     Confidence = "unknown"
)

// TokenBreakdown contains mutually exclusive nullable token components.
type TokenBreakdown struct {
	InputNonCached     *int64 `json:"inputNonCached,omitempty"`
	CacheRead          *int64 `json:"cacheRead,omitempty"`
	CacheWrite         *int64 `json:"cacheWrite,omitempty"`
	CacheWrite5m       *int64 `json:"cacheWrite5m,omitempty"`
	CacheWrite1h       *int64 `json:"cacheWrite1h,omitempty"`
	OutputNonReasoning *int64 `json:"outputNonReasoning,omitempty"`
	OutputReasoning    *int64 `json:"outputReasoning,omitempty"`
}

// KnownTokenInput names every mutually exclusive known component.
type KnownTokenInput struct {
	InputNonCached     int64
	CacheRead          int64
	CacheWrite         int64
	CacheWrite5m       int64
	CacheWrite1h       int64
	OutputNonReasoning int64
	OutputReasoning    int64
}

// KnownTokenBreakdown constructs a breakdown whose every component is known.
func KnownTokenBreakdown(input KnownTokenInput) TokenBreakdown {
	return TokenBreakdown{
		InputNonCached: knownInt64(input.InputNonCached), CacheRead: knownInt64(input.CacheRead),
		CacheWrite: knownInt64(input.CacheWrite), CacheWrite5m: knownInt64(input.CacheWrite5m),
		CacheWrite1h: knownInt64(input.CacheWrite1h), OutputNonReasoning: knownInt64(input.OutputNonReasoning),
		OutputReasoning: knownInt64(input.OutputReasoning),
	}
}

// InclusiveTokenTotals names provider totals that still include subcomponents.
type InclusiveTokenTotals struct {
	InputTotal      int64
	CacheRead       int64
	CacheWrite      int64
	CacheWrite5m    int64
	CacheWrite1h    int64
	OutputTotal     int64
	OutputReasoning int64
}

// NormalizeInclusiveUsage splits inclusive input/output totals exactly once.
func NormalizeInclusiveUsage(input InclusiveTokenTotals) (TokenBreakdown, error) {
	values := []int64{
		input.InputTotal, input.CacheRead, input.CacheWrite, input.CacheWrite5m,
		input.CacheWrite1h, input.OutputTotal, input.OutputReasoning,
	}
	for _, value := range values {
		if value < 0 {
			return TokenBreakdown{}, fmt.Errorf("token counts must not be negative")
		}
	}
	cached, ok := boundedSum(input.InputTotal, input.CacheRead, input.CacheWrite, input.CacheWrite5m, input.CacheWrite1h)
	if !ok || input.OutputReasoning > input.OutputTotal {
		return TokenBreakdown{}, fmt.Errorf("exclusive token components exceed totals")
	}
	return KnownTokenBreakdown(KnownTokenInput{
		InputNonCached: input.InputTotal - cached, CacheRead: input.CacheRead,
		CacheWrite: input.CacheWrite, CacheWrite5m: input.CacheWrite5m, CacheWrite1h: input.CacheWrite1h,
		OutputNonReasoning: input.OutputTotal - input.OutputReasoning, OutputReasoning: input.OutputReasoning,
	}), nil
}

// LongContextDimensions carries totals used by explicit provider rules.
type LongContextDimensions struct {
	RequestInputTokens *int64 `json:"requestInputTokens,omitempty"`
	SessionInputTokens *int64 `json:"sessionInputTokens,omitempty"`
}

// Attempt is the complete pure-function input for one price estimate.
type Attempt struct {
	Provider                     string
	BillingSurface               string
	Region                       string
	Tier                         string
	Model                        string
	At                           time.Time
	Usage                        TokenBreakdown
	ToolCalls                    int64
	UnclassifiedCacheWriteTokens *int64
	Context                      LongContextDimensions
}

// CostRange preserves a bounded result when one pricing dimension is unknown.
type CostRange struct {
	MinMicroUSD int64 `json:"minMicroUsd"`
	MaxMicroUSD int64 `json:"maxMicroUsd"`
	MinNanoUSD  int64 `json:"minNanoUsd"`
	MaxNanoUSD  int64 `json:"maxNanoUsd"`
}

// Result freezes calculation and provenance for historical persistence.
type Result struct {
	CostMicroUSD      *int64     `json:"costMicroUsd,omitempty"`
	CostNanoUSD       *int64     `json:"costNanoUsd,omitempty"`
	CostRange         *CostRange `json:"costRange,omitempty"`
	Coverage          bool       `json:"coverage"`
	Confidence        Confidence `json:"confidence"`
	CatalogVersion    string     `json:"catalogVersion"`
	PricingSnapshotID string     `json:"pricingSnapshotId,omitempty"`
	CanonicalModel    string     `json:"canonicalModel,omitempty"`
	Family            string     `json:"family,omitempty"`
	Rule              string     `json:"rule"`
	SourceURL         string     `json:"sourceUrl,omitempty"`
	Source            CostSource `json:"source,omitempty"`
}

func knownInt64(value int64) *int64 {
	return &value
}

func boundedSum(limit int64, values ...int64) (int64, bool) {
	total := int64(0)
	for _, value := range values {
		if value > limit-total {
			return 0, false
		}
		total += value
	}
	return total, true
}

func validLongContextDimensions(dimensions LongContextDimensions) bool {
	values := []*int64{dimensions.RequestInputTokens, dimensions.SessionInputTokens}
	for _, value := range values {
		if value != nil && *value < 0 {
			return false
		}
	}
	return true
}
