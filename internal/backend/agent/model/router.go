// router.go 按模型标识选择 OpenAI 或 Anthropic 兼容适配器。
package modeladapter

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"cursor/internal/codexauth"
	"cursor/internal/modelchannel"
	legacyruntime "cursor/internal/runtime"
)

// Router 是 MVP 阶段的模型适配路由器。
type Router struct {
	// openai 负责 OpenAI 兼容流式请求。
	openai ModelAdapter
	// anthropic 负责 Anthropic 兼容流式请求。
	anthropic ModelAdapter
	// resolver 负责从本地配置中解析实际模型通道。
	resolver ChannelResolver
}

type ChannelResolver interface {
	SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error)
	ProviderStreamIdleTimeout(context.Context) time.Duration
}

func (router *Router) selectChannel(ctx context.Context, req StreamRequest) (*legacyruntime.ResolvedChannel, error) {
	requestedModel := strings.TrimSpace(req.ModelID)
	preferredChannelID := previousCacheFrontierValue(req.RequestKnobs, "resolved_channel_id")
	previousModel := previousCacheFrontierValue(req.RequestKnobs, "model")
	preferPrevious := preferredChannelID != "" && (requestedModel == "" ||
		modelchannel.IsMetaModelAlias(requestedModel) ||
		requestedModel == preferredChannelID ||
		(requestedModel == previousModel && previousModel != ""))

	if preferPrevious {
		if channel, err := router.resolver.SelectChannelForModel(ctx, preferredChannelID); err == nil && channel != nil {
			annotateChannelResolution(req.RequestKnobs, requestedModel, preferredChannelID, channel.ID, true, "previous_cache_domain")
			return channel, nil
		}
	}

	channel, err := router.resolver.SelectChannelForModel(ctx, requestedModel)
	if err != nil {
		return nil, err
	}
	if channel != nil {
		reason := "requested_model"
		if preferPrevious {
			reason = "previous_channel_unavailable"
		}
		annotateChannelResolution(req.RequestKnobs, requestedModel, preferredChannelID, channel.ID, false, reason)
	}
	return channel, nil
}

func annotateChannelResolution(requestKnobs map[string]any, requestedModel string, preferredChannelID string, selectedChannelID string, sticky bool, reason string) {
	if requestKnobs == nil {
		return
	}
	requestKnobs["channel_resolution"] = map[string]any{
		"requested_model":      strings.TrimSpace(requestedModel),
		"preferred_channel_id": strings.TrimSpace(preferredChannelID),
		"selected_channel_id":  strings.TrimSpace(selectedChannelID),
		"sticky":               sticky,
		"reason":               strings.TrimSpace(reason),
	}
}

// NewRouter 创建模型适配路由器。
func NewRouter(resolver ChannelResolver) *Router {
	return &Router{
		openai:    NewOpenAIAdapter(),
		anthropic: NewAnthropicAdapter(),
		resolver:  resolver,
	}
}

// Stream 根据模型标识选择具体 provider 并转发请求。
func (router *Router) Stream(ctx context.Context, req StreamRequest, sink func(ModelEvent) error) error {
	if router == nil || router.resolver == nil {
		return fmt.Errorf("model adapter resolver is unavailable")
	}
	channel, err := router.selectChannel(ctx, req)
	if err != nil {
		return err
	}
	if channel == nil {
		return fmt.Errorf("no available channel for model %q", req.ModelID)
	}

	resolved := req
	resolved.Provider = strings.TrimSpace(channel.Provider)
	resolved.BaseURL = strings.TrimSpace(channel.BaseURL)
	resolved.APIKey = strings.TrimSpace(channel.APIKey)
	resolved.CredentialSource = strings.TrimSpace(channel.CredentialSource)
	if resolved.CredentialSource == LocalCodexCredentialSource {
		// 凭据铁律:本机账号渠道 APIKey 恒空,凭据由 codexauth 运行时注入;
		// 注入必须发生在 openai.go 的 APIKey 非空校验之前,即 router 层。
		resolved.APIKey = codexauth.Token()
		if resolved.APIKey == "" {
			return fmt.Errorf("本机 Codex 登录态不可用，请先运行 codex login")
		}
	}
	resolved.ProviderModelID = strings.TrimSpace(channel.Model)
	resolved.ResolvedChannelID = strings.TrimSpace(channel.ID)
	resolved.ResolvedChannelName = strings.TrimSpace(channel.Name)
	resolved.ResolvedContextWindowTokens = channel.ContextWindowTokens
	resolved.ReasoningEffort = openAIReasoningEffortFromRuntime(channel.ReasoningEffort)
	resolved.OpenAIEndpoint = strings.TrimSpace(channel.OpenAIEndpoint)
	resolved.OpenAIExtraParamsEnabled = channel.OpenAIExtraParamsEnabled
	resolved.OpenAIExtraParamsJSON = strings.TrimSpace(channel.OpenAIExtraParamsJSON)
	resolved.PromptCacheMode = strings.TrimSpace(channel.PromptCacheMode)
	resolved.CustomHeadersEnabled = channel.CustomHeadersEnabled
	resolved.CustomHeadersJSON = strings.TrimSpace(channel.CustomHeadersJSON)
	resolved.AnthropicExtraParamsEnabled = channel.AnthropicExtraParamsEnabled
	resolved.AnthropicExtraParamsJSON = strings.TrimSpace(channel.AnthropicExtraParamsJSON)
	resolved.AnthropicImagePlacement = strings.TrimSpace(channel.AnthropicImagePlacement)
	resolved.AnthropicMaxTokens = channel.AnthropicMaxTokens
	resolved.AnthropicThinkingEffort = strings.TrimSpace(channel.AnthropicThinkingEffort)
	resolved.ThinkingBudgetTokens = channel.ThinkingBudgetTokens
	resolved.ProviderStreamIdleTimeout = router.resolver.ProviderStreamIdleTimeout(ctx)
	runtimeThinkingEffort := normalizeRuntimeThinkingEffort(req.ThinkingEffort)
	if runtimeThinkingEffort != "" {
		resolved.ThinkingEffort = runtimeThinkingEffort
		if runtimeThinkingEffort == "disabled" {
			resolved.ReasoningEffort = ""
			resolved.AnthropicThinkingEffort = ""
		} else {
			resolved.ReasoningEffort = openAIReasoningEffortFromRuntime(runtimeThinkingEffort)
			resolved.AnthropicThinkingEffort = runtimeThinkingEffort
		}
	} else {
		resolved.ThinkingEffort = ""
	}
	if resolved.MaxTokens <= 0 && channel.MaxTokens > 0 {
		resolved.MaxTokens = channel.MaxTokens
	}
	if req.MaxTokens > 0 && (resolved.AnthropicMaxTokens <= 0 || req.MaxTokens < resolved.AnthropicMaxTokens) {
		resolved.AnthropicMaxTokens = req.MaxTokens
	}
	if resolved.AnthropicMaxTokens <= 0 && resolved.MaxTokens > 0 {
		resolved.AnthropicMaxTokens = resolved.MaxTokens
	}
	if resolved.ProviderModelID == "" {
		resolved.ProviderModelID = strings.TrimSpace(req.ModelID)
	}
	resolved.Messages = sanitizeProviderMessages(req.Messages)
	resolved.StableMessages = sanitizeProviderMessages(req.StableMessages)
	stableCandidateCount := len(resolved.StableMessages)
	stablePrefixSafe, stablePrefixReason := providerMessagesHaveStablePrefix(resolved.Messages, resolved.StableMessages)
	if !stablePrefixSafe {
		resolved.StableMessages = nil
	}
	if resolved.RequestKnobs != nil {
		resolved.RequestKnobs["stable_prefix"] = map[string]any{
			"safe":                    stablePrefixSafe,
			"reason":                  stablePrefixReason,
			"full_message_count":      len(resolved.Messages),
			"candidate_message_count": stableCandidateCount,
			"verified_message_count":  len(resolved.StableMessages),
		}
	}
	if resolved.RequestKnobs != nil {
		resolved.RequestKnobs["max_tokens"] = resolved.MaxTokens
		if runtimeThinkingEffort != "" {
			resolved.RequestKnobs["runtime_thinking_effort"] = runtimeThinkingEffort
		} else {
			delete(resolved.RequestKnobs, "runtime_thinking_effort")
		}
		if resolved.Provider == "openai" {
			if strings.TrimSpace(resolved.ReasoningEffort) != "" {
				resolved.RequestKnobs["reasoning_effort"] = strings.TrimSpace(resolved.ReasoningEffort)
			} else {
				delete(resolved.RequestKnobs, "reasoning_effort")
			}
			resolved.RequestKnobs["openai_endpoint"] = resolved.OpenAIEndpoint
			resolved.RequestKnobs["openai_extra_params_enabled"] = resolved.OpenAIExtraParamsEnabled
			resolved.RequestKnobs["custom_headers_enabled"] = resolved.CustomHeadersEnabled
		} else if resolved.Provider == "anthropic" {
			delete(resolved.RequestKnobs, "reasoning_effort")
			resolved.RequestKnobs["custom_headers_enabled"] = resolved.CustomHeadersEnabled
			resolved.RequestKnobs["anthropic_extra_params_enabled"] = resolved.AnthropicExtraParamsEnabled
			anthropicMaxTokens := maxAnthropicTokens(resolved)
			resolved.RequestKnobs["max_tokens"] = anthropicMaxTokens
			resolved.RequestKnobs["anthropic_max_tokens"] = anthropicMaxTokens
			if strings.TrimSpace(resolved.AnthropicThinkingEffort) != "" {
				resolved.RequestKnobs["anthropic_thinking_effort"] = anthropicThinkingEffort(resolved)
			} else {
				delete(resolved.RequestKnobs, "anthropic_thinking_effort")
			}
		}
	}

	// 即将真正转发给上游适配器,登记渠道活跃度(见 activity.go 键选型说明)。
	MarkProviderActivity(resolved.CredentialSource)

	switch resolved.Provider {
	case "anthropic":
		return router.anthropic.Stream(ctx, resolved, sink)
	case "openai":
		return router.openai.Stream(ctx, resolved, sink)
	default:
		return fmt.Errorf("unsupported provider %q", resolved.Provider)
	}
}

func providerMessagesHaveStablePrefix(full []Message, stable []Message) (bool, string) {
	if len(stable) == 0 {
		return false, "empty_stable_snapshot"
	}
	if len(stable) > len(full) {
		return false, "stable_snapshot_longer_than_full"
	}
	for index := range stable {
		if !reflect.DeepEqual(stable[index], full[index]) {
			return false, fmt.Sprintf("message_mismatch_at_%d", index)
		}
	}
	return true, "verified"
}

// sanitizeProviderMessages removes replay-only placeholders and trims trailing
// assistant prefill so providers that require a user/tool terminal message do
// not reject the request.
func sanitizeProviderMessages(input []Message) []Message {
	if len(input) == 0 {
		return nil
	}

	filtered := make([]Message, 0, len(input))
	for _, message := range input {
		if isAssistantPlaceholderMessage(message) {
			continue
		}
		filtered = append(filtered, message)
	}
	// Trim against the original pass boundaries before removing merge barriers.
	// Merging first can hide an orphan call behind a later pass's matching ID.
	filtered = trimDanglingAssistantToolCalls(filtered)
	filtered = mergeAdjacentAssistantToolCallMessages(filtered)
	for len(filtered) > 0 && isAssistantPrefillMessage(filtered[len(filtered)-1]) {
		filtered = filtered[:len(filtered)-1]
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func isAssistantPlaceholderMessage(message Message) bool {
	if strings.TrimSpace(message.Role) != "assistant" {
		return false
	}
	if len(message.ToolCalls) > 0 || len(message.ContentParts) > 0 {
		return false
	}
	if strings.TrimSpace(message.ToolCallID) != "" || strings.TrimSpace(message.Name) != "" {
		return false
	}
	if strings.TrimSpace(message.ReasoningContent) != "" {
		return false
	}
	if strings.TrimSpace(message.ReasoningSignature) != "" {
		return false
	}
	switch strings.TrimSpace(message.Content) {
	case "":
		return true
	default:
		return false
	}
}

func isAssistantPrefillMessage(message Message) bool {
	if strings.TrimSpace(message.Role) != "assistant" {
		return false
	}
	if len(message.ToolCalls) > 0 {
		return false
	}
	if strings.TrimSpace(message.ToolCallID) != "" || strings.TrimSpace(message.Name) != "" {
		return false
	}
	return strings.TrimSpace(message.Content) != "" || strings.TrimSpace(message.ReasoningContent) != ""
}

func mergeAdjacentAssistantToolCallMessages(input []Message) []Message {
	if len(input) == 0 {
		return nil
	}
	merged := make([]Message, 0, len(input))
	for _, raw := range input {
		message := cloneProviderMessage(raw)
		if mergeProviderAssistantToolCalls(&merged, message) {
			continue
		}
		merged = append(merged, message)
	}
	return merged
}

func cloneProviderMessage(message Message) Message {
	cloned := message
	if len(message.ContentParts) > 0 {
		cloned.ContentParts = append([]ContentPart(nil), message.ContentParts...)
	}
	if len(message.ToolCalls) > 0 {
		cloned.ToolCalls = append([]ToolCallDescriptor(nil), message.ToolCalls...)
	}
	if len(message.OpenAIResponsesReasoningSummary) > 0 {
		cloned.OpenAIResponsesReasoningSummary = append([]byte(nil), message.OpenAIResponsesReasoningSummary...)
	}
	return cloned
}

func mergeProviderAssistantToolCalls(messages *[]Message, message Message) bool {
	if len(*messages) == 0 {
		return false
	}
	last := &(*messages)[len(*messages)-1]
	if !canMergeProviderAssistantToolCalls(*last, message) {
		return false
	}
	startIndex := len(last.ToolCalls)
	for index, toolCall := range message.ToolCalls {
		item := toolCall
		item.Index = startIndex + index
		last.ToolCalls = append(last.ToolCalls, item)
	}
	last.ReasoningContent = mergeProviderReasoning(last.ReasoningContent, message.ReasoningContent)
	// Compatible metadata is already identical; preserve it byte-for-byte.
	return true
}

func canMergeProviderAssistantToolCalls(last Message, current Message) bool {
	if strings.TrimSpace(last.Role) != "assistant" || strings.TrimSpace(current.Role) != "assistant" {
		return false
	}
	if len(current.ToolCalls) == 0 {
		return false
	}
	if strings.TrimSpace(last.ToolCallID) != "" || strings.TrimSpace(last.Name) != "" {
		return false
	}
	if strings.TrimSpace(current.ToolCallID) != "" || strings.TrimSpace(current.Name) != "" {
		return false
	}
	if strings.TrimSpace(current.Content) != "" || len(current.ContentParts) > 0 {
		return false
	}
	return last.ReasoningSignature == current.ReasoningSignature &&
		last.ReasoningSignatureSource == current.ReasoningSignatureSource &&
		last.OpenAIResponsesReasoningID == current.OpenAIResponsesReasoningID &&
		last.OpenAIResponsesReasoningStatus == current.OpenAIResponsesReasoningStatus &&
		reflect.DeepEqual(last.OpenAIResponsesReasoningSummary, current.OpenAIResponsesReasoningSummary)
}

func mergeProviderReasoning(left string, right string) string {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	switch {
	case left == "":
		return right
	case right == "", right == left:
		return left
	default:
		return left + "\n\n" + right
	}
}

func mergeProviderReasoningSignature(left string, right string) string {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	switch {
	case left == "":
		return right
	case right == "", right == left:
		return left
	default:
		return ""
	}
}

func mergeProviderReasoningSignatureSource(left string, right string) string {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	switch {
	case left == "":
		return right
	case right == "", right == left:
		return left
	default:
		return ""
	}
}

func mergeProviderReasoningMetadata(last *Message, current Message) {
	if last == nil {
		return
	}
	leftSignature := strings.TrimSpace(last.ReasoningSignature)
	rightSignature := strings.TrimSpace(current.ReasoningSignature)
	mergedSignature := mergeProviderReasoningSignature(leftSignature, rightSignature)
	last.ReasoningSignature = mergedSignature
	if mergedSignature == "" {
		last.ReasoningSignatureSource = ""
		last.OpenAIResponsesReasoningID = ""
		last.OpenAIResponsesReasoningStatus = ""
		last.OpenAIResponsesReasoningSummary = nil
		return
	}
	if leftSignature == "" && rightSignature != "" {
		last.ReasoningSignatureSource = strings.TrimSpace(current.ReasoningSignatureSource)
		last.OpenAIResponsesReasoningID = current.OpenAIResponsesReasoningID
		last.OpenAIResponsesReasoningStatus = current.OpenAIResponsesReasoningStatus
		last.OpenAIResponsesReasoningSummary = append([]byte(nil), current.OpenAIResponsesReasoningSummary...)
		return
	}
	if leftSignature == rightSignature {
		last.ReasoningSignatureSource = mergeProviderReasoningSignatureSource(last.ReasoningSignatureSource, current.ReasoningSignatureSource)
		if strings.TrimSpace(last.OpenAIResponsesReasoningID) == "" {
			last.OpenAIResponsesReasoningID = current.OpenAIResponsesReasoningID
		}
		if strings.TrimSpace(last.OpenAIResponsesReasoningStatus) == "" {
			last.OpenAIResponsesReasoningStatus = current.OpenAIResponsesReasoningStatus
		}
		if len(last.OpenAIResponsesReasoningSummary) == 0 {
			last.OpenAIResponsesReasoningSummary = append([]byte(nil), current.OpenAIResponsesReasoningSummary...)
		}
	}
}

// providerToolResponseWindowEnd 返回 assistant tool-call 消息的响应收集窗口右边界（不含）。
// 窗口内除 tool 结果消息外，还允许出现同轮穿插的纯文本 assistant 消息：
// 部分模型会在同一条响应里先输出 function_call 再输出说明文本，回放顺序为
// assistant[tool_call] -> assistant[text] -> tool[result]，若只收集紧邻的 tool 消息，
// 会把有结果回放的调用误判为悬空而整条剥掉。
func providerToolResponseWindowEnd(messages []Message, index int) int {
	// Before results begin, consecutive assistant calls belong to one pass;
	// after results begin, another call message starts a separate pass.
	end := index + 1
	resultsStarted := false
	for end < len(messages) {
		candidate := messages[end]
		switch {
		case strings.TrimSpace(candidate.Role) == "tool":
			resultsStarted = true
			end++
		case strings.TrimSpace(candidate.Role) == "assistant" && (len(candidate.ToolCalls) == 0 || !resultsStarted):
			// Distinct reasoning items may split one tool pass across messages.
			end++
		default:
			return end
		}
	}
	return end
}

func trimDanglingAssistantToolCalls(input []Message) []Message {
	if len(input) == 0 {
		return nil
	}
	survivingToolCallIDs := make(map[int]map[string]struct{})
	survivingToolResults := make(map[int]struct{})
	for index := 0; index < len(input); index++ {
		message := input[index]
		if strings.TrimSpace(message.Role) != "assistant" || len(message.ToolCalls) == 0 {
			continue
		}
		// Collect each pass once, even when distinct reasoning items split its
		// calls over many assistant messages.
		responded := make(map[string][]int)
		windowEnd := providerToolResponseWindowEnd(input, index)
		for scan := index + 1; scan < windowEnd; scan++ {
			if strings.TrimSpace(input[scan].Role) != "tool" {
				continue
			}
			if toolCallID := strings.TrimSpace(input[scan].ToolCallID); toolCallID != "" {
				responded[toolCallID] = append(responded[toolCallID], scan)
			}
		}
		for callIndex := index; callIndex < windowEnd; callIndex++ {
			if strings.TrimSpace(input[callIndex].Role) != "assistant" {
				continue
			}
			for _, toolCall := range input[callIndex].ToolCalls {
				if toolCallID := strings.TrimSpace(toolCall.ID); toolCallID != "" {
					if results, ok := responded[toolCallID]; ok {
						if survivingToolCallIDs[callIndex] == nil {
							survivingToolCallIDs[callIndex] = make(map[string]struct{})
						}
						survivingToolCallIDs[callIndex][toolCallID] = struct{}{}
						for _, result := range results {
							survivingToolResults[result] = struct{}{}
						}
					}
				}
			}
		}
		index = windowEnd - 1
	}
	trimmed := make([]Message, 0, len(input))
	for index, item := range input {
		message := cloneProviderMessage(item)
		if strings.TrimSpace(message.Role) == "assistant" && len(message.ToolCalls) > 0 {
			nextToolCalls := make([]ToolCallDescriptor, 0, len(message.ToolCalls))
			for _, toolCall := range message.ToolCalls {
				if _, ok := survivingToolCallIDs[index][strings.TrimSpace(toolCall.ID)]; !ok {
					continue
				}
				toolCall.Index = len(nextToolCalls)
				nextToolCalls = append(nextToolCalls, toolCall)
			}
			if len(nextToolCalls) == 0 {
				if strings.TrimSpace(message.Content) == "" && len(message.ContentParts) == 0 && strings.TrimSpace(message.ReasoningContent) == "" {
					continue
				}
				message.ToolCalls = nil
			} else {
				message.ToolCalls = nextToolCalls
			}
			trimmed = append(trimmed, message)
			continue
		}
		if strings.TrimSpace(message.Role) == "tool" && strings.TrimSpace(message.ToolCallID) != "" {
			if _, ok := survivingToolResults[index]; !ok {
				continue
			}
		}
		trimmed = append(trimmed, message)
	}
	return trimmed
}

func normalizeRuntimeThinkingEffort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "disabled", "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(raw))
	case "disable", "off", "none", "false", "no", "0":
		return "disabled"
	case "very_high", "very-high", "veryhigh", "x-high", "extra_high", "extra-high", "extrahigh":
		return "xhigh"
	case "maximum":
		return "max"
	default:
		return ""
	}
}

func openAIReasoningEffortFromRuntime(runtimeThinkingEffort string) string {
	switch normalizeRuntimeThinkingEffort(runtimeThinkingEffort) {
	case "low", "medium", "high", "xhigh", "max":
		return normalizeRuntimeThinkingEffort(runtimeThinkingEffort)
	default:
		return ""
	}
}
