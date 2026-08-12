package relay

import (
	"encoding/json"
	"fmt"
	"math"

	usagepkg "cursor/internal/usage"
)

type ProviderUsage struct {
	Provider, Model, Status, RequestID string
	BillingSurface, Region, Tier       string
	TokenUsage                         usagepkg.TokenUsage
}
type anthropicUsageWire struct {
	InputTokens              *int64 `json:"input_tokens"`
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
	OutputTokens             *int64 `json:"output_tokens"`
	ServiceTier              string `json:"service_tier"`
	InferenceGeo             string `json:"inference_geo"`
	CacheCreation            struct {
		FiveMinutes *int64 `json:"ephemeral_5m_input_tokens"`
		OneHour     *int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	OutputDetails struct {
		ThinkingTokens *int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}
type anthropicPayloadWire struct {
	Provider       string             `json:"provider"`
	ID             string             `json:"id"`
	RequestID      string             `json:"request_id"`
	Model          string             `json:"model"`
	Status         string             `json:"status"`
	StopReason     string             `json:"stop_reason"`
	BillingSurface string             `json:"billing_surface"`
	Region         string             `json:"region"`
	Tier           string             `json:"tier"`
	Usage          anthropicUsageWire `json:"usage"`
	Delta          struct {
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
}
type openAIUsageWire struct {
	InputTokens       *int64              `json:"input_tokens"`
	PromptTokens      *int64              `json:"prompt_tokens"`
	OutputTokens      *int64              `json:"output_tokens"`
	CompletionTokens  *int64              `json:"completion_tokens"`
	TotalTokens       *int64              `json:"total_tokens"`
	CacheWriteTokens  *int64              `json:"cache_write_tokens"`
	InputDetails      openAIInputDetails  `json:"input_tokens_details"`
	PromptDetails     openAIInputDetails  `json:"prompt_tokens_details"`
	OutputDetails     openAIOutputDetails `json:"output_tokens_details"`
	CompletionDetails openAIOutputDetails `json:"completion_tokens_details"`
}
type openAIInputDetails struct {
	CachedTokens     *int64 `json:"cached_tokens"`
	CacheWriteTokens *int64 `json:"cache_write_tokens"`
}
type openAIOutputDetails struct {
	ReasoningTokens *int64 `json:"reasoning_tokens"`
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
	Usage          openAIUsageWire    `json:"usage"`
	Response       *openAIPayloadWire `json:"response"`
	Choices        []struct {
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}
type openAICounts struct{ input, output, total, cached, write, reasoning *int64 }

func ParseAnthropicUsage(payload []byte) (ProviderUsage, error) {
	var wire anthropicPayloadWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return ProviderUsage{}, err
	}
	result := ProviderUsage{
		Provider: firstNonEmpty(wire.Provider, "anthropic"), Model: wire.Model, Status: firstNonEmpty(wire.Status, wire.StopReason, wire.Delta.StopReason),
		RequestID: firstNonEmpty(wire.RequestID, wire.ID), BillingSurface: wire.BillingSurface,
		Region: firstNonEmpty(wire.Usage.InferenceGeo, wire.Region),
		Tier:   firstNonEmpty(wire.Usage.ServiceTier, wire.Tier),
	}
	tokens, err := anthropicTokens(wire.Usage)
	result.TokenUsage = tokens
	return result, err
}
func ParseOpenAIUsage(payload []byte) (ProviderUsage, error) {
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
		Provider: firstNonEmpty(outer.Provider, wire.Provider, "openai"), Model: wire.Model, Status: status,
		RequestID:      firstNonEmpty(wire.RequestID, wire.ID, outer.RequestID, outer.ID),
		BillingSurface: firstNonEmpty(outer.BillingSurface, wire.BillingSurface),
		Region:         firstNonEmpty(outer.Region, wire.Region),
		Tier:           firstNonEmpty(wire.ServiceTier, wire.Tier, outer.ServiceTier, outer.Tier),
	}
	tokens, err := openAITokens(wire.Usage)
	result.TokenUsage = tokens
	return result, err
}
func anthropicTokens(wire anthropicUsageWire) (usagepkg.TokenUsage, error) {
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
func anthropicCacheParts(wire anthropicUsageWire) (five, one, unknown, billed *int64, count int, err error) {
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
func openAITokens(wire openAIUsageWire) (usagepkg.TokenUsage, error) {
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
func extractOpenAICounts(wire openAIUsageWire) (openAICounts, error) {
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
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
