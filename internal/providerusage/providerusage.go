package providerusage

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	usagepkg "cursor/internal/usage"
)

// ProviderUsage 是从 provider 原始响应中提取出的统一用量事实。
type ProviderUsage struct {
	Provider, Model, Status, RequestID string
	BillingSurface, Region, Tier       string
	TokenUsage                         usagepkg.TokenUsage
}

// FlatUsage 是 adapter 与轻量历史链路使用的扁平 token 视图。
// Present 字段保留“未知”和“明确为 0”的区别。
type FlatUsage struct {
	InputNonCached    int64
	InputPresent      bool
	OutputTotal       int64
	OutputPresent     bool
	CacheRead         int64
	CacheWrite        int64
	UsagePresent      bool
	CacheReadPresent  bool
	CacheWritePresent bool
}

// AnthropicUsage 覆盖 Messages API 当前公开的 usage 形态。
type AnthropicUsage struct {
	InputTokens              *int64 `json:"input_tokens,omitempty"`
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens,omitempty"`
	OutputTokens             *int64 `json:"output_tokens,omitempty"`
	ServiceTier              string `json:"service_tier,omitempty"`
	InferenceGeo             string `json:"inference_geo,omitempty"`
	CacheCreation            struct {
		FiveMinutes *int64 `json:"ephemeral_5m_input_tokens,omitempty"`
		OneHour     *int64 `json:"ephemeral_1h_input_tokens,omitempty"`
	} `json:"cache_creation,omitempty"`
	OutputDetails struct {
		ThinkingTokens *int64 `json:"thinking_tokens,omitempty"`
	} `json:"output_tokens_details,omitempty"`
}

// OpenAIUsage 同时覆盖 Responses 与 Chat Completions 的字段别名。
type OpenAIUsage struct {
	InputTokens       *int64              `json:"input_tokens,omitempty"`
	PromptTokens      *int64              `json:"prompt_tokens,omitempty"`
	OutputTokens      *int64              `json:"output_tokens,omitempty"`
	CompletionTokens  *int64              `json:"completion_tokens,omitempty"`
	TotalTokens       *int64              `json:"total_tokens,omitempty"`
	CacheWriteTokens  *int64              `json:"cache_write_tokens,omitempty"`
	InputDetails      OpenAIInputDetails  `json:"input_tokens_details,omitempty"`
	PromptDetails     OpenAIInputDetails  `json:"prompt_tokens_details,omitempty"`
	OutputDetails     OpenAIOutputDetails `json:"output_tokens_details,omitempty"`
	CompletionDetails OpenAIOutputDetails `json:"completion_tokens_details,omitempty"`
}

type OpenAIInputDetails struct {
	CachedTokens     *int64 `json:"cached_tokens,omitempty"`
	CacheWriteTokens *int64 `json:"cache_write_tokens,omitempty"`
}

type OpenAIOutputDetails struct {
	ReasoningTokens *int64 `json:"reasoning_tokens,omitempty"`
}

// OpenAIUsageAccumulator 合并流式响应里的部分 usage 快照。
// 每个明确出现的字段覆盖旧值；缺失字段保留旧值，因此显式 0 不会退化为 unknown。
// TotalTokens 不参与累积：兼容端点可能在字段尚未完整时报告阶段性 total，adapter
// 只需要以原始 input total 为基准拆分 ordinary/cache read/cache write。
type OpenAIUsageAccumulator struct {
	input      *int64
	output     *int64
	cacheRead  *int64
	cacheWrite *int64
	reasoning  *int64
	present    bool
}

// Apply 合并一份部分 usage，并返回当前完整的扁平视图。
func (accumulator *OpenAIUsageAccumulator) Apply(wire OpenAIUsage) (FlatUsage, error) {
	if accumulator == nil {
		return FlatUsage{}, fmt.Errorf("OpenAI usage accumulator is nil")
	}
	if _, err := NormalizeOpenAI(wire); err != nil {
		return FlatUsage{}, err
	}
	counts, err := extractOpenAICounts(wire)
	if err != nil {
		return FlatUsage{}, err
	}

	next := *accumulator
	next.present = true
	updateOpenAICount := func(target **int64, value *int64) {
		if value == nil {
			return
		}
		copied := *value
		*target = &copied
	}
	updateOpenAICount(&next.input, counts.input)
	updateOpenAICount(&next.output, counts.output)
	updateOpenAICount(&next.cacheRead, counts.cached)
	updateOpenAICount(&next.cacheWrite, counts.write)
	updateOpenAICount(&next.reasoning, counts.reasoning)

	flat, err := next.flatten()
	if err != nil {
		return FlatUsage{}, err
	}
	*accumulator = next
	return flat, nil
}

func (accumulator OpenAIUsageAccumulator) flatten() (FlatUsage, error) {
	if accumulator.input == nil && accumulator.output == nil && accumulator.cacheRead == nil && accumulator.cacheWrite == nil && accumulator.reasoning == nil {
		return FlatUsage{UsagePresent: accumulator.present}, nil
	}
	flat, err := FlattenOpenAIUsage(OpenAIUsage{
		InputTokens:  accumulator.input,
		OutputTokens: accumulator.output,
		InputDetails: OpenAIInputDetails{
			CachedTokens:     accumulator.cacheRead,
			CacheWriteTokens: accumulator.cacheWrite,
		},
		OutputDetails: OpenAIOutputDetails{ReasoningTokens: accumulator.reasoning},
	})
	flat.UsagePresent = flat.UsagePresent || accumulator.present
	return flat, err
}

type anthropicPayloadWire struct {
	Provider       string         `json:"provider"`
	ID             string         `json:"id"`
	RequestID      string         `json:"request_id"`
	Model          string         `json:"model"`
	Status         string         `json:"status"`
	StopReason     string         `json:"stop_reason"`
	BillingSurface string         `json:"billing_surface"`
	Region         string         `json:"region"`
	Tier           string         `json:"tier"`
	Usage          AnthropicUsage `json:"usage"`
	Delta          struct {
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
}

type openAIPayloadWire struct {
	Provider       string             `json:"provider"`
	ID             string             `json:"id"`
	RequestID      string             `json:"request_id"`
	Model          string             `json:"model"`
	Status         string             `json:"status"`
	BillingSurface string             `json:"billing_surface"`
	Region         string             `json:"region"`
	Tier           string             `json:"tier"`
	ServiceTier    string             `json:"service_tier"`
	Usage          OpenAIUsage        `json:"usage"`
	Response       *openAIPayloadWire `json:"response"`
	Choices        []struct {
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

type openAICounts struct{ input, output, total, cached, write, reasoning *int64 }

func ParseAnthropic(payload []byte) (ProviderUsage, error) {
	var wire anthropicPayloadWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return ProviderUsage{}, err
	}
	result := ProviderUsage{
		Provider:       firstNonEmpty(wire.Provider, "anthropic"),
		Model:          wire.Model,
		Status:         firstNonEmpty(wire.Status, wire.StopReason, wire.Delta.StopReason),
		RequestID:      firstNonEmpty(wire.RequestID, wire.ID),
		BillingSurface: wire.BillingSurface,
		Region:         firstNonEmpty(wire.Usage.InferenceGeo, wire.Region),
		Tier:           firstNonEmpty(wire.Usage.ServiceTier, wire.Tier),
	}
	tokens, err := NormalizeAnthropic(wire.Usage)
	result.TokenUsage = tokens
	return result, err
}

func ParseOpenAI(payload []byte) (ProviderUsage, error) {
	var outer openAIPayloadWire
	if err := json.Unmarshal(payload, &outer); err != nil {
		return ProviderUsage{}, err
	}
	wire := &outer
	if outer.Response != nil {
		wire = outer.Response
	}
	status := wire.Status
	if status == "" && len(wire.Choices) > 0 {
		status = wire.Choices[0].FinishReason
	}
	result := ProviderUsage{
		Provider:       firstNonEmpty(outer.Provider, wire.Provider, "openai"),
		Model:          wire.Model,
		Status:         status,
		RequestID:      firstNonEmpty(wire.RequestID, wire.ID, outer.RequestID, outer.ID),
		BillingSurface: firstNonEmpty(outer.BillingSurface, wire.BillingSurface),
		Region:         firstNonEmpty(outer.Region, wire.Region),
		Tier:           firstNonEmpty(wire.ServiceTier, wire.Tier, outer.ServiceTier, outer.Tier),
	}
	tokens, err := NormalizeOpenAI(wire.Usage)
	result.TokenUsage = tokens
	return result, err
}

func NormalizeAnthropic(wire AnthropicUsage) (usagepkg.TokenUsage, error) {
	reasoning := wire.OutputDetails.ThinkingTokens
	five, one, unknown, billed, detailCount, err := anthropicCacheParts(wire)
	if err != nil {
		return usagepkg.TokenUsage{}, err
	}
	semanticOutput := wire.OutputTokens
	if semanticOutput == nil {
		semanticOutput = reasoning
	}
	_, rawCount, err := inspectCounts(wire.InputTokens, wire.CacheReadInputTokens, billed, semanticOutput)
	if err != nil {
		return usagepkg.TokenUsage{}, err
	}
	if rawCount+detailCount == 0 {
		return usagepkg.TokenUsage{}, fmt.Errorf("Anthropic usage has no token counts")
	}
	if wire.OutputTokens != nil && reasoning != nil && (*reasoning < 0 || *reasoning > *wire.OutputTokens) {
		return usagepkg.TokenUsage{}, fmt.Errorf("Anthropic reasoning tokens exceed output total")
	}
	tokens := usagepkg.TokenUsage{
		InputNonCached: wire.InputTokens, InputCacheRead: wire.CacheReadInputTokens,
		InputCacheWrite5m: five, InputCacheWrite1h: one, InputCacheWriteUnknown: unknown,
		OutputReasoning: reasoning,
	}
	if wire.OutputTokens != nil && reasoning != nil {
		tokens.OutputNonReasoning = usagepkg.Int64(*wire.OutputTokens - *reasoning)
	}
	return tokens, nil
}

func NormalizeOpenAI(wire OpenAIUsage) (usagepkg.TokenUsage, error) {
	counts, err := extractOpenAICounts(wire)
	if err != nil {
		return usagepkg.TokenUsage{}, err
	}
	_, mainCount, err := inspectCounts(counts.input, counts.output)
	if err != nil {
		return usagepkg.TokenUsage{}, err
	}
	if mainCount == 0 && counts.total == nil && counts.cached == nil && counts.write == nil && counts.reasoning == nil {
		return usagepkg.TokenUsage{}, fmt.Errorf("OpenAI usage has no token counts")
	}
	if err := validateOpenAITotals(counts); err != nil {
		return usagepkg.TokenUsage{}, err
	}
	tokens := usagepkg.TokenUsage{
		InputCacheRead: counts.cached, InputCacheWrite: counts.write, OutputReasoning: counts.reasoning,
	}
	if counts.input != nil && counts.cached != nil {
		write := int64(0)
		if counts.write != nil {
			write = *counts.write
		}
		tokens.InputNonCached = usagepkg.Int64(*counts.input - *counts.cached - write)
	}
	if counts.output != nil && counts.reasoning != nil {
		tokens.OutputNonReasoning = usagepkg.Int64(*counts.output - *counts.reasoning)
	}
	return tokens, nil
}

// FlattenOpenAIUsage 返回 adapter 所需的运行时总量，同时保留 cache presence。
// 当 provider 只给 input total 而不提供 cache details 时，InputNonCached 暂存该总量，
// 但 CacheReadPresent=false，统计层会把它归入不可观测输入而非真实 miss。
func FlattenOpenAIUsage(wire OpenAIUsage) (FlatUsage, error) {
	tokens, err := NormalizeOpenAI(wire)
	if err != nil {
		return FlatUsage{}, err
	}
	counts, err := extractOpenAICounts(wire)
	if err != nil {
		return FlatUsage{}, err
	}
	flat := Flatten(tokens)
	if counts.input != nil {
		cached, write := int64(0), int64(0)
		if counts.cached != nil {
			cached = *counts.cached
		}
		if counts.write != nil {
			write = *counts.write
		}
		flat.InputNonCached = *counts.input - cached - write
		flat.InputPresent = true
	}
	if counts.output != nil {
		flat.OutputTotal = *counts.output
		flat.OutputPresent = true
	}
	flat.UsagePresent = flat.UsagePresent || flat.InputPresent || flat.OutputPresent || counts.total != nil
	return flat, nil
}

// FlattenAnthropicUsage 返回 Messages adapter 的运行时总量。
func FlattenAnthropicUsage(wire AnthropicUsage) (FlatUsage, error) {
	tokens, err := NormalizeAnthropic(wire)
	if err != nil {
		return FlatUsage{}, err
	}
	flat := Flatten(tokens)
	if wire.InputTokens != nil {
		flat.InputNonCached = *wire.InputTokens
		flat.InputPresent = true
	}
	if wire.OutputTokens != nil {
		flat.OutputTotal = *wire.OutputTokens
		flat.OutputPresent = true
	}
	flat.UsagePresent = flat.UsagePresent || flat.InputPresent || flat.OutputPresent
	return flat, nil
}

func Flatten(tokens usagepkg.TokenUsage) FlatUsage {
	flat := FlatUsage{}
	flat.InputNonCached, flat.InputPresent = known(tokens.InputNonCached)
	flat.CacheRead, flat.CacheReadPresent = known(tokens.InputCacheRead)
	flat.CacheWrite, flat.CacheWritePresent = cacheWriteTotal(tokens)
	outputNonReasoning, outputNonReasoningPresent := known(tokens.OutputNonReasoning)
	outputReasoning, outputReasoningPresent := known(tokens.OutputReasoning)
	flat.OutputTotal = outputNonReasoning + outputReasoning
	flat.OutputPresent = outputNonReasoningPresent || outputReasoningPresent
	flat.UsagePresent = flat.InputPresent || flat.CacheReadPresent || flat.CacheWritePresent || flat.OutputPresent
	return flat
}

func anthropicCacheParts(wire AnthropicUsage) (five, one, unknown, billed *int64, count int, err error) {
	five, one = wire.CacheCreation.FiveMinutes, wire.CacheCreation.OneHour
	sum, count, err := inspectCounts(five, one)
	if err != nil {
		return nil, nil, nil, nil, count, err
	}
	total := wire.CacheCreationInputTokens
	if total == nil {
		if count > 0 {
			billed = usagepkg.Int64(sum)
		}
		return five, one, nil, billed, count, nil
	}
	if _, _, err = inspectCounts(total); err != nil || sum > *total || count == 2 && sum != *total {
		return nil, nil, nil, nil, count, fmt.Errorf("inconsistent Anthropic cache creation total")
	}
	billed = total
	if count == 0 {
		unknown = total
	} else if count == 1 {
		unknown = usagepkg.Int64(*total - sum)
	}
	return five, one, unknown, billed, count + 1, nil
}

func extractOpenAICounts(wire OpenAIUsage) (openAICounts, error) {
	counts := openAICounts{total: wire.TotalTokens}
	var err error
	if counts.input, err = selectCount("input", wire.InputTokens, wire.PromptTokens); err != nil {
		return counts, err
	}
	if counts.output, err = selectCount("output", wire.OutputTokens, wire.CompletionTokens); err != nil {
		return counts, err
	}
	counts.cached, err = selectCount("cached input", wire.InputDetails.CachedTokens, wire.PromptDetails.CachedTokens)
	if err != nil {
		return counts, err
	}
	counts.write, err = selectCount("cache write", wire.InputDetails.CacheWriteTokens, wire.PromptDetails.CacheWriteTokens, wire.CacheWriteTokens)
	if err != nil {
		return counts, err
	}
	counts.reasoning, err = selectCount("reasoning output", wire.OutputDetails.ReasoningTokens, wire.CompletionDetails.ReasoningTokens)
	return counts, err
}

func validateOpenAITotals(counts openAICounts) error {
	components := []*int64{counts.input, counts.output}
	if counts.input == nil {
		components = append(components, counts.cached, counts.write)
	}
	if counts.output == nil {
		components = append(components, counts.reasoning)
	}
	lowerBound, _, err := inspectCounts(components...)
	if err != nil {
		return err
	}
	if _, _, err = inspectCounts(counts.total); err != nil {
		return err
	}
	if counts.total != nil {
		if lowerBound > *counts.total {
			return fmt.Errorf("OpenAI component exceeds total tokens")
		}
		if counts.input != nil && counts.output != nil && lowerBound != *counts.total {
			return fmt.Errorf("inconsistent OpenAI total tokens")
		}
	}
	if counts.input != nil {
		cached, write := int64(0), int64(0)
		if counts.cached != nil {
			cached = *counts.cached
		}
		if counts.write != nil {
			write = *counts.write
		}
		if cached < 0 || write < 0 || cached > *counts.input || write > *counts.input-cached {
			return fmt.Errorf("OpenAI cached input exceeds input total")
		}
	}
	if counts.output != nil && counts.reasoning != nil && (*counts.reasoning < 0 || *counts.reasoning > *counts.output) {
		return fmt.Errorf("OpenAI reasoning tokens exceed output total")
	}
	return nil
}

func cacheWriteTotal(tokens usagepkg.TokenUsage) (int64, bool) {
	if tokens.InputCacheWrite != nil {
		return nonNegative(*tokens.InputCacheWrite), true
	}
	values := []*int64{tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown}
	total, present := int64(0), false
	for _, value := range values {
		if value == nil {
			continue
		}
		present = true
		total += nonNegative(*value)
	}
	return total, present
}

func known(value *int64) (int64, bool) {
	if value == nil {
		return 0, false
	}
	return nonNegative(*value), true
}

func nonNegative(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

func inspectCounts(values ...*int64) (int64, int, error) {
	sum, count := int64(0), 0
	for _, value := range values {
		if value == nil {
			continue
		}
		if *value < 0 || *value > math.MaxInt64-sum {
			return 0, count, fmt.Errorf("token counts are negative or overflow int64")
		}
		sum += *value
		count++
	}
	return sum, count, nil
}

func selectCount(name string, values ...*int64) (*int64, error) {
	var selected *int64
	for _, value := range values {
		if value == nil {
			continue
		}
		if selected != nil && *selected != *value {
			return nil, fmt.Errorf("conflicting OpenAI %s aliases", name)
		}
		selected = value
	}
	return selected, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
