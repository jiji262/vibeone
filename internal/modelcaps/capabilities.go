// Package modelcaps 提供官方已知模型 ID 的内置能力表。
//
// 设计约束：
//   - 纯数据 + 纯函数，不依赖任何内部包，供 config 归一化与 model adapter 共用。
//   - 零值表示「未知」，调用方据此保留自己的默认值，能力表不负责兜底策略。
//   - 查找按「精确 ID → 族群前缀 → 未知」三级降级，第三方中转站的别名 ID
//     （如 claude-opus-5、gpt-5.6-sol）靠族群前缀拿到合理默认值。
package modelcaps

import (
	"strconv"
	"strings"
)

// ThinkingMode 描述模型对推理开关的接受程度。
type ThinkingMode string

const (
	// ThinkingModeUnknown 表示未收录，调用方不应据此改变请求形态。
	ThinkingModeUnknown ThinkingMode = ""
	// ThinkingModeOptional 表示推理可显式关闭。
	ThinkingModeOptional ThinkingMode = "optional"
	// ThinkingModeForced 表示模型始终推理，显式关闭会被上游拒绝。
	ThinkingModeForced ThinkingMode = "forced"
)

// AnthropicContext1MBetaHeader 是 Anthropic 1M 上下文所需的 beta 标记。
const AnthropicContext1MBetaHeader = "context-1m-2025-08-07"

// anthropicDefaultContextWindowTokens 是 Anthropic 未启用 1M beta 时的上下文上限。
const anthropicDefaultContextWindowTokens = 200_000

var (
	anthropicPromptCache    = PromptCacheCapability{Implicit: false, Explicit: true, MinimumTokens: 1_024, MaxExplicitWrites: 4}
	openAIGPT56PromptCache  = PromptCacheCapability{Implicit: true, Explicit: true, MinimumTokens: 1_024, MaxExplicitWrites: 3}
	openAILegacyPromptCache = PromptCacheCapability{Implicit: true, Explicit: false, MinimumTokens: 2_048}
)

// PromptCacheCapability 描述模型原生 prompt-cache 断点能力。
type PromptCacheCapability struct {
	Implicit          bool
	Explicit          bool
	MinimumTokens     int
	MaxExplicitWrites int
}

// Capability 表示单个模型的内置能力，字段为零值时代表未知。
type Capability struct {
	ContextWindowTokens int
	MaxOutputTokens     int
	ThinkingMode        ThinkingMode
	PromptCache         PromptCacheCapability
	// Context1MCapable 表示该模型可通过 beta 标记扩展到 1M 上下文。
	Context1MCapable bool
}

type prefixRule struct {
	Prefix     string
	Capability Capability
}

// anthropicExact 收录官方 Anthropic 模型 ID 的公开能力参数。
var anthropicExact = map[string]Capability{
	"claude-3-haiku-20240307":    {ContextWindowTokens: 200_000, MaxOutputTokens: 4_096, ThinkingMode: ThinkingModeOptional},
	"claude-3-opus-20240229":     {ContextWindowTokens: 200_000, MaxOutputTokens: 4_096, ThinkingMode: ThinkingModeOptional},
	"claude-3-5-haiku-20241022":  {ContextWindowTokens: 200_000, MaxOutputTokens: 8_192, ThinkingMode: ThinkingModeOptional},
	"claude-3-5-sonnet-20241022": {ContextWindowTokens: 200_000, MaxOutputTokens: 8_192, ThinkingMode: ThinkingModeOptional},
	"claude-3-5-sonnet-20240620": {ContextWindowTokens: 200_000, MaxOutputTokens: 8_192, ThinkingMode: ThinkingModeOptional},
	"claude-3-7-sonnet-20250219": {ContextWindowTokens: 200_000, MaxOutputTokens: 64_000, ThinkingMode: ThinkingModeOptional},
	"claude-sonnet-4-20250514":   {ContextWindowTokens: 200_000, MaxOutputTokens: 64_000, ThinkingMode: ThinkingModeOptional, Context1MCapable: true},
	"claude-opus-4-20250514":     {ContextWindowTokens: 200_000, MaxOutputTokens: 32_000, ThinkingMode: ThinkingModeOptional},
	"claude-opus-4-1-20250805":   {ContextWindowTokens: 200_000, MaxOutputTokens: 32_000, ThinkingMode: ThinkingModeOptional},
	"claude-sonnet-4-5-20250929": {ContextWindowTokens: 200_000, MaxOutputTokens: 64_000, ThinkingMode: ThinkingModeOptional, Context1MCapable: true},
	"claude-haiku-4-5-20251001":  {ContextWindowTokens: 200_000, MaxOutputTokens: 64_000, ThinkingMode: ThinkingModeOptional},
	"claude-opus-4-5-20251101":   {ContextWindowTokens: 200_000, MaxOutputTokens: 64_000, ThinkingMode: ThinkingModeOptional},
}

// openAIExact 收录官方 OpenAI 模型 ID 的公开能力参数。
var openAIExact = map[string]Capability{
	"gpt-4o":       {ContextWindowTokens: 128_000, MaxOutputTokens: 16_384},
	"gpt-4o-mini":  {ContextWindowTokens: 128_000, MaxOutputTokens: 16_384},
	"gpt-4.1":      {ContextWindowTokens: 1_047_576, MaxOutputTokens: 32_768},
	"gpt-4.1-mini": {ContextWindowTokens: 1_047_576, MaxOutputTokens: 32_768},
	"gpt-4.1-nano": {ContextWindowTokens: 1_047_576, MaxOutputTokens: 32_768},
	"o3":           {ContextWindowTokens: 200_000, MaxOutputTokens: 100_000},
	"o3-mini":      {ContextWindowTokens: 200_000, MaxOutputTokens: 100_000},
	"o4-mini":      {ContextWindowTokens: 200_000, MaxOutputTokens: 100_000},
	"gpt-5":        {ContextWindowTokens: 400_000, MaxOutputTokens: 128_000},
	"gpt-5-mini":   {ContextWindowTokens: 400_000, MaxOutputTokens: 128_000},
	"gpt-5-nano":   {ContextWindowTokens: 400_000, MaxOutputTokens: 128_000},
	"gpt-5-codex":  {ContextWindowTokens: 400_000, MaxOutputTokens: 128_000},
}

// anthropicPrefixes 兜底第三方中转站的 Claude 别名，按最长前缀优先匹配。
var anthropicPrefixes = []prefixRule{
	{Prefix: "claude-opus-", Capability: Capability{ContextWindowTokens: 200_000, MaxOutputTokens: 64_000}},
	{Prefix: "claude-sonnet-", Capability: Capability{ContextWindowTokens: 200_000, MaxOutputTokens: 64_000, Context1MCapable: true}},
	{Prefix: "claude-haiku-", Capability: Capability{ContextWindowTokens: 200_000, MaxOutputTokens: 64_000}},
	{Prefix: "claude-", Capability: Capability{ContextWindowTokens: 200_000, MaxOutputTokens: 32_000}},
}

// openAIPrefixes 兜底第三方中转站的 GPT 别名，按最长前缀优先匹配。
var openAIPrefixes = []prefixRule{
	{Prefix: "gpt-5", Capability: Capability{ContextWindowTokens: 400_000, MaxOutputTokens: 128_000}},
	{Prefix: "gpt-4.1", Capability: Capability{ContextWindowTokens: 1_047_576, MaxOutputTokens: 32_768}},
	{Prefix: "gpt-4o", Capability: Capability{ContextWindowTokens: 128_000, MaxOutputTokens: 16_384}},
	{Prefix: "o3", Capability: Capability{ContextWindowTokens: 200_000, MaxOutputTokens: 100_000}},
	{Prefix: "o4", Capability: Capability{ContextWindowTokens: 200_000, MaxOutputTokens: 100_000}},
}

// Lookup 返回指定 provider 下模型 ID 的内置能力，未收录时返回零值。
func Lookup(providerType string, modelID string) Capability {
	id := normalizeModelID(modelID)
	if id == "" {
		return Capability{}
	}
	switch normalizeProviderType(providerType) {
	case "anthropic":
		capability := lookupIn(anthropicExact, anthropicPrefixes, id)
		if capability != (Capability{}) {
			capability.PromptCache = anthropicPromptCache
		}
		return capability
	case "openai":
		capability := lookupIn(openAIExact, openAIPrefixes, id)
		if capability == (Capability{}) {
			if isOpenAIGPT56OrNewer(id) {
				capability.PromptCache = openAIGPT56PromptCache
			}
			return capability
		}
		if isOpenAIGPT56OrNewer(id) {
			capability.PromptCache = openAIGPT56PromptCache
		} else {
			capability.PromptCache = openAILegacyPromptCache
		}
		return capability
	default:
		return Capability{}
	}
}

func lookupIn(exact map[string]Capability, prefixes []prefixRule, modelID string) Capability {
	if capability, ok := exact[modelID]; ok {
		return capability
	}
	best := Capability{}
	bestPrefixLen := 0
	for _, rule := range prefixes {
		if !strings.HasPrefix(modelID, rule.Prefix) {
			continue
		}
		if len(rule.Prefix) <= bestPrefixLen {
			continue
		}
		best = rule.Capability
		bestPrefixLen = len(rule.Prefix)
	}
	return best
}

// ResolveContextWindowTokens 在配置留空（<=0）时回退到内置能力值。
func ResolveContextWindowTokens(providerType string, modelID string, configured int) int {
	if configured > 0 {
		return configured
	}
	return Lookup(providerType, modelID).ContextWindowTokens
}

// ResolveMaxOutputTokens 在配置留空（<=0）时回退到内置能力值。
func ResolveMaxOutputTokens(providerType string, modelID string, configured int) int {
	if configured > 0 {
		return configured
	}
	return Lookup(providerType, modelID).MaxOutputTokens
}

// AnthropicBetaHeaders 返回本次请求需要附加的 anthropic-beta 标记。
//
// 只有当生效上下文窗口超过 Anthropic 默认 200K 时才申请 1M beta，
// 这样用户手填的 1000000 与能力表推导出的值走同一条判定路径。
func AnthropicBetaHeaders(modelID string, contextWindowTokens int) []string {
	if contextWindowTokens <= anthropicDefaultContextWindowTokens {
		return nil
	}
	if !SupportsAnthropicContext1M(modelID) {
		return nil
	}
	return []string{AnthropicContext1MBetaHeader}
}

// SupportsAnthropicContext1M 判断模型是否可通过 beta 标记使用 1M 上下文。
//
// 未收录的模型返回 true：用户显式配置了超过 200K 的窗口即视为知情选择，
// 缺失 beta 标记只会让上游按 200K 截断，附带标记不会破坏兼容性。
func SupportsAnthropicContext1M(modelID string) bool {
	id := normalizeModelID(modelID)
	if id == "" {
		return false
	}
	if capability, ok := anthropicExact[id]; ok {
		return capability.Context1MCapable
	}
	return true
}

// AcceptsDisabledThinking 判断是否可以向该模型下发 thinking:{type:"disabled"}。
func AcceptsDisabledThinking(providerType string, modelID string) bool {
	return Lookup(providerType, modelID).ThinkingMode != ThinkingModeForced
}

func isOpenAIGPT56OrNewer(modelID string) bool {
	const prefix = "gpt-"
	if !strings.HasPrefix(modelID, prefix) {
		return false
	}
	versionText := strings.TrimPrefix(modelID, prefix)
	end := 0
	for end < len(versionText) {
		char := versionText[end]
		if (char < '0' || char > '9') && char != '.' {
			break
		}
		end++
	}
	parts := strings.Split(versionText[:end], ".")
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		return false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 5 {
		return false
	}
	if major > 5 {
		return true
	}
	if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
		return false
	}
	minor, err := strconv.Atoi(parts[1])
	return err == nil && minor >= 6
}

func normalizeModelID(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func normalizeProviderType(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
