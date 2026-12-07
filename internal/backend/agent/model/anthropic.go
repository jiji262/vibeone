// anthropic.go 实现 Anthropic Messages 兼容流式适配器。
package modeladapter

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	"cursor/internal/modelcaps"
	"cursor/internal/netproxy"
	"cursor/internal/promptcache"
	"cursor/internal/providerusage"
)

// AnthropicAdapter 实现 Anthropic 兼容流式请求。
type AnthropicAdapter struct {
	// client 负责发送 HTTP 请求。
	client *http.Client
}

type anthropicToolAccumulator struct {
	CallID                 string
	Name                   string
	Args                   strings.Builder
	LastEmittedPath        string
	LastStreamContent      string
	LastCreatePlanSnapshot string
}

type anthropicTool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description,omitempty"`
	InputSchema  map[string]any `json:"input_schema"`
	CacheControl map[string]any `json:"cache_control,omitempty"`
}

const (
	anthropicThinkOpenTag            = "<think>"
	anthropicThinkCloseTag           = "</think>"
	anthropicBillingHeaderSystemText = "x-anthropic-billing-header: cc_version=2.1.179.61a; cc_entrypoint=cli; cch=37703;"
)

type anthropicContentPartKind string

const (
	anthropicContentPartText              anthropicContentPartKind = "text"
	anthropicContentPartReasoning         anthropicContentPartKind = "reasoning"
	anthropicContentPartThinkingCompleted anthropicContentPartKind = "thinking_completed"
)

type anthropicContentPart struct {
	Kind anthropicContentPartKind
	Text string
}

// anthropicThinkTagParser 负责把 text_delta 里的 <think> 标签拆回 reasoning 流。
type anthropicThinkTagParser struct {
	carry   string
	inThink bool
}

func (parser *anthropicThinkTagParser) Consume(text string) []anthropicContentPart {
	if parser == nil || text == "" {
		return nil
	}
	input := parser.carry + text
	parser.carry = ""
	parts := make([]anthropicContentPart, 0, 4)
	for input != "" {
		if parser.inThink {
			closeIndex := strings.Index(input, anthropicThinkCloseTag)
			if closeIndex >= 0 {
				if closeIndex > 0 {
					parts = append(parts, anthropicContentPart{
						Kind: anthropicContentPartReasoning,
						Text: input[:closeIndex],
					})
				}
				parts = append(parts, anthropicContentPart{Kind: anthropicContentPartThinkingCompleted})
				parser.inThink = false
				input = input[closeIndex+len(anthropicThinkCloseTag):]
				continue
			}
			carryLen := anthropicTrailingTagPrefixLength(input, anthropicThinkCloseTag)
			if emitText := input[:len(input)-carryLen]; emitText != "" {
				parts = append(parts, anthropicContentPart{
					Kind: anthropicContentPartReasoning,
					Text: emitText,
				})
			}
			parser.carry = input[len(input)-carryLen:]
			break
		}

		openIndex := strings.Index(input, anthropicThinkOpenTag)
		if openIndex >= 0 {
			if openIndex > 0 {
				parts = append(parts, anthropicContentPart{
					Kind: anthropicContentPartText,
					Text: input[:openIndex],
				})
			}
			parser.inThink = true
			input = input[openIndex+len(anthropicThinkOpenTag):]
			continue
		}
		carryLen := anthropicTrailingTagPrefixLength(input, anthropicThinkOpenTag)
		if emitText := input[:len(input)-carryLen]; emitText != "" {
			parts = append(parts, anthropicContentPart{
				Kind: anthropicContentPartText,
				Text: emitText,
			})
		}
		parser.carry = input[len(input)-carryLen:]
		break
	}
	return parts
}

func (parser *anthropicThinkTagParser) Flush() []anthropicContentPart {
	if parser == nil || parser.carry == "" {
		return nil
	}
	kind := anthropicContentPartText
	if parser.inThink {
		kind = anthropicContentPartReasoning
	}
	text := parser.carry
	parser.carry = ""
	return []anthropicContentPart{{
		Kind: kind,
		Text: text,
	}}
}

// NewAnthropicAdapter 创建一个 Anthropic 兼容适配器。
func NewAnthropicAdapter() *AnthropicAdapter {
	return &AnthropicAdapter{
		client: netproxy.NewHTTPClient(0),
	}
}

func anthropicEndpointURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	parsed, err := url.Parse(base)
	if err != nil || strings.TrimSpace(parsed.Host) == "" {
		if ProviderURLHasEndpoint(base, "/v1/messages", "/messages") {
			return base
		}
		return base + "/v1/messages"
	}
	pathValue := strings.TrimRight(parsed.Path, "/")
	if strings.HasSuffix(strings.ToLower(pathValue), "/messages") {
		parsed.Path = pathValue
		parsed.RawPath = ""
		parsed.Fragment = ""
		return parsed.String()
	}
	if anthropicPathHasVersion(pathValue) {
		pathValue += "/messages"
	} else {
		pathValue += "/v1/messages"
	}
	parsed.Path = pathValue
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

// shouldRelocateAnthropicImages 只服从 Provider 级兼容覆盖。
// auto 默认保持原位置，避免每个 tool pass 把历史图片搬到新的末条 user 消息而重写前缀。
func isOfficialAnthropicBaseURL(baseURL string) bool {
	base := strings.ToLower(strings.TrimSpace(baseURL))
	return base != "" && strings.Contains(base, "api.anthropic.com")
}

func shouldRelocateAnthropicImages(override string) bool {
	return promptcache.ResolveAnthropicImagePlacement(override) == promptcache.ImagePlacementRelocateLastUser
}

// ApplyAnthropicCompatibleAuthHeaders 同时兼容 Anthropic 原生 x-api-key 和 Bearer token 代理。
func ApplyAnthropicCompatibleAuthHeaders(httpReq *http.Request, apiKey string) {
	if httpReq == nil {
		return
	}
	token := anthropicCompatibleAuthToken(apiKey)
	if token == "" {
		return
	}
	httpReq.Header.Set("x-api-key", token)
	httpReq.Header.Set("Authorization", "Bearer "+token)
}

// AnthropicEndpointURL 导出给 relay 复用同一套 /v1/messages 端点拼接规则,
// 保证中继与 Cursor 路径对同一 BaseURL 打到同一上游端点。
func AnthropicEndpointURL(baseURL string) string {
	return anthropicEndpointURL(baseURL)
}

func anthropicCompatibleAuthToken(apiKey string) string {
	token := strings.TrimSpace(apiKey)
	if len(token) >= len("Bearer ") && strings.EqualFold(token[:len("Bearer ")], "Bearer ") {
		token = strings.TrimSpace(token[len("Bearer "):])
	}
	return token
}

func anthropicProviderSystemValue(baseURL string, systemParts []string) any {
	if !isOfficialAnthropicBaseURL(baseURL) {
		if len(systemParts) == 0 {
			return nil
		}
		return strings.Join(systemParts, "\n\n")
	}
	blocks := []map[string]any{{
		"type": "text",
		"text": anthropicBillingHeaderSystemText,
	}}
	if len(systemParts) > 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": strings.Join(systemParts, "\n\n"),
		})
	}
	return blocks
}

// Stream 发送 Messages 流式请求，并解析统一模型事件。
func (adapter *AnthropicAdapter) Stream(ctx context.Context, req StreamRequest, sink func(ModelEvent) error) error {
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if baseURL == "" {
		return fmt.Errorf("anthropic base url is empty")
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		return fmt.Errorf("anthropic api key is empty")
	}
	modelID := strings.TrimSpace(req.ProviderModelID)
	if modelID == "" {
		modelID = strings.TrimSpace(req.ModelID)
	}
	if modelID == "" {
		return fmt.Errorf("anthropic model id is empty")
	}

	startedAt := time.Now().UTC()
	finishedAt := time.Time{}
	requestURL := anthropicEndpointURL(baseURL)
	body := cloneRequestBodyOverride(req.RequestBodyOverride)
	generatedBody := len(body) == 0
	var stableProviderMessages []anthropicMessage
	cacheFrontier := anthropicCacheFrontier{}
	currentCacheIdentity := cacheIdentity{}
	stablePrefixReason := "request_body_override"
	if generatedBody {
		thinkingConfig := buildAnthropicThinkingConfig(req)
		relocateImages := shouldRelocateAnthropicImages(req.AnthropicImagePlacement)
		thinkingBlocksExpected := anthropicThinkingBlocksExpected(thinkingConfig)
		systemParts, messages, err := normalizeAnthropicProviderMessages(req.Messages, thinkingBlocksExpected, relocateImages)
		if err != nil {
			return err
		}
		if len(req.StableMessages) > 0 {
			stableSystemParts, stableMessages, stableErr := normalizeAnthropicProviderMessages(req.StableMessages, thinkingBlocksExpected, relocateImages)
			switch {
			case stableErr != nil:
				stablePrefixReason = "stable_normalize_failed"
			case !anthropicCanonicalEqual(stableSystemParts, systemParts):
				stablePrefixReason = "system_prefix_mismatch"
			default:
				stableProviderMessages = stableMessages
				stablePrefixReason = "candidate_normalized"
			}
		} else {
			stablePrefixReason = "empty_stable_snapshot"
		}

		tools := make([]anthropicTool, 0, len(req.Tools))
		for _, raw := range req.Tools {
			var descriptor struct {
				Function struct {
					Name        string         `json:"name"`
					Description string         `json:"description"`
					Parameters  map[string]any `json:"parameters"`
				} `json:"function"`
			}
			if err := json.Unmarshal(raw, &descriptor); err != nil {
				finishedAt = time.Now().UTC()
				draftBody := map[string]any{
					"model":          modelID,
					"messages":       messages,
					"stream":         true,
					"max_tokens":     req.MaxTokens,
					"tool_raw_count": len(req.Tools),
				}
				if systemValue := anthropicProviderSystemValue(baseURL, systemParts); systemValue != nil {
					draftBody["system"] = systemValue
				}
				recordLLMRequestArtifact(req, "anthropic", modelID, "POST", requestURL, draftBody)
				recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", modelID, startedAt, time.Time{}, finishedAt, "", 0, 0, 0, 0, err))
				return err
			}
			tools = append(tools, anthropicTool{
				Name:        strings.TrimSpace(descriptor.Function.Name),
				Description: strings.TrimSpace(descriptor.Function.Description),
				InputSchema: descriptor.Function.Parameters,
			})
		}

		body = map[string]any{
			"model":      modelID,
			"messages":   messages,
			"stream":     true,
			"max_tokens": maxAnthropicTokens(req),
		}
		if len(tools) > 0 {
			body["tools"] = tools
		}
		if systemValue := anthropicProviderSystemValue(baseURL, systemParts); systemValue != nil {
			body["system"] = systemValue
		}
	}
	// applyAnthropicThinkingConfig 在 override 块之外无条件调用，确保 RequestBodyOverride
	// 路径与正常构造路径行为一致：disabled 时强制 thinking:{type:disabled} 并清理冲突字段，
	// 非 disabled 时按 AnthropicThinkingEffort 写 adaptive 配置。与 openai.go 的
	// applyOpenAIThinkingDisable 对称——后者也是无条件在两条路径之后调用。
	applyAnthropicThinkingConfig(body, req)
	if err := ApplyAnthropicExtraParams(body, req.AnthropicExtraParamsEnabled, req.AnthropicExtraParamsJSON); err != nil {
		finishedAt = time.Now().UTC()
		recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", modelID, startedAt, time.Time{}, finishedAt, "", 0, 0, 0, 0, err))
		return err
	}
	if generatedBody {
		// cache_control 由最终请求映射独占；先清除 extra params 或兼容层遗留的标记，
		// 再验证稳定快照并按最多四类位置重新写入，避免断点超量或边界污染。
		clearAnthropicCacheControls(body)
		stableMessageCount, finalReason := anthropicFinalStableMessageCount(body, stableProviderMessages)
		stablePrefixReason = finalReason
		cacheFrontier = buildAnthropicCacheFrontier(body, stableMessageCount)
		body = cloneRequestBodyOverride(body)
		applyAnthropicCacheBreakpoints(body, cacheFrontier.BreakpointPositions)
		cacheFrontier = hashAnthropicCacheFrontier(body, cacheFrontier)
		effectiveModelID := providerBodyModelID(body, modelID)
		currentCacheIdentity = cacheIdentity{
			Provider:  "anthropic",
			ChannelID: strings.TrimSpace(req.ResolvedChannelID),
			RouteID:   promptcache.RouteID("anthropic", baseURL, requestURL),
			Endpoint:  providerRequestPath(requestURL),
			ModelID:   effectiveModelID,
			Policy:    "explicit",
			DomainID:  promptcache.DomainID("anthropic", req.ResolvedChannelID, baseURL, requestURL, effectiveModelID),
		}
		req.RequestKnobs = annotateAnthropicRequestKnobs(req.RequestKnobs, body, cacheFrontier, currentCacheIdentity)
		setRequestKnob(req, "anthropic_image_placement", string(promptcache.ResolveAnthropicImagePlacement(req.AnthropicImagePlacement)))
		setRequestKnob(req, "stable_prefix_final_reason", stablePrefixReason)
	}
	resolvedRequestModelID := providerBodyModelID(body, modelID)
	cacheDiagnostics := cacheDiagnosticsFromRequest(req, requestURL)
	recordLLMRequestArtifact(req, "anthropic", resolvedRequestModelID, "POST", requestURL, body)

	payload, err := json.Marshal(body)
	if err != nil {
		finishedAt = time.Now().UTC()
		recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", modelID, startedAt, time.Time{}, finishedAt, "", 0, 0, 0, 0, err))
		return err
	}

	streamCtx, streamIdle := newProviderStreamIdleWatchdog(ctx, req.ProviderStreamIdleTimeout)
	defer streamIdle.Stop()

	buildHTTPRequest := func(requestPayload []byte) func(context.Context) (*http.Request, error) {
		return func(requestContext context.Context) (*http.Request, error) {
			httpReq, err := http.NewRequestWithContext(requestContext, http.MethodPost, requestURL, bytes.NewReader(requestPayload))
			if err != nil {
				return nil, err
			}
			ApplyAnthropicCompatibleAuthHeaders(httpReq, apiKey)
			httpReq.Header.Set("anthropic-version", "2023-06-01")
			httpReq.Header.Set("content-type", "application/json")
			httpReq.Header.Set("User-Agent", AnthropicClaudeCodeUserAgent)
			applyAnthropicBetaHeaders(httpReq, resolvedRequestModelID, req.ResolvedContextWindowTokens)
			if err := ApplyCustomHeaders(httpReq, req.CustomHeadersEnabled, req.CustomHeadersJSON); err != nil {
				return nil, err
			}
			return httpReq, nil
		}
	}

	resp, err := doProviderRequestWithRetry(streamCtx, adapter.client, "anthropic", req.RequestID, req.ModelCallID, buildHTTPRequest(payload))
	if err != nil {
		if idleErr := streamIdle.Err(); idleErr != nil {
			err = idleErr
		}
		finishedAt = time.Now().UTC()
		recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", modelID, startedAt, time.Time{}, finishedAt, "", 0, 0, 0, 0, err))
		return err
	}

	// 部分模型（含第三方中转站的强制推理别名）会拒绝 thinking:{type:"disabled"}
	// 并返回 400。这里按运行时证据回退一次「不带 thinking 字段」的等价请求，
	// 避免为每个别名 ID 维护静态名单。
	if retryBody, ok := anthropicThinkingDisableFallbackBody(body, req, resp.StatusCode); ok {
		if generatedBody {
			cacheFrontier = hashAnthropicCacheFrontier(retryBody, cacheFrontier)
			currentCacheIdentity.ModelID = providerBodyModelID(retryBody, modelID)
			currentCacheIdentity.DomainID = promptcache.DomainID("anthropic", req.ResolvedChannelID, baseURL, requestURL, currentCacheIdentity.ModelID)
			req.RequestKnobs = annotateAnthropicRequestKnobs(req.RequestKnobs, retryBody, cacheFrontier, currentCacheIdentity)
			cacheDiagnostics = cacheDiagnosticsFromRequest(req, requestURL)
		}
		if retryPayload, marshalErr := json.Marshal(retryBody); marshalErr == nil {
			_ = resp.Body.Close()
			setRequestKnob(req, "anthropic_thinking_disable_fallback", true)
			body = retryBody
			recordLLMRequestArtifact(req, "anthropic", providerBodyModelID(retryBody, modelID), "POST", requestURL, retryBody)
			retryResp, retryErr := doProviderRequestWithRetry(streamCtx, adapter.client, "anthropic", req.RequestID, req.ModelCallID, buildHTTPRequest(retryPayload))
			if retryErr != nil {
				if idleErr := streamIdle.Err(); idleErr != nil {
					retryErr = idleErr
				}
				finishedAt = time.Now().UTC()
				recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", modelID, startedAt, time.Time{}, finishedAt, "", 0, 0, 0, 0, retryErr))
				return retryErr
			}
			resp = retryResp
		}
	}
	streamIdle.AttachBody(resp.Body)
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err = buildHTTPStatusError("anthropic adapter", resp)
		finishedAt = time.Now().UTC()
		recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", modelID, startedAt, time.Time{}, finishedAt, "", 0, 0, 0, 0, err))
		return err
	}

	type anthropicUsage = providerusage.AnthropicUsage

	type contentBlock struct {
		Type  string `json:"type"`
		ID    string `json:"id"`
		Name  string `json:"name"`
		Text  string `json:"text"`
		Input any    `json:"input"`
	}
	type anthropicEvent struct {
		Type         string       `json:"type"`
		RequestID    string       `json:"request_id"`
		Index        int          `json:"index"`
		ContentBlock contentBlock `json:"content_block"`
		Message      struct {
			Model string         `json:"model"`
			Usage anthropicUsage `json:"usage"`
		} `json:"message"`
		Usage anthropicUsage `json:"usage"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
			Signature   string `json:"signature"`
			StopReason  string `json:"stop_reason"`
		} `json:"delta"`
		Error *struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}

	toolBlocks := make(map[int]*anthropicToolAccumulator)
	thinkingStarted := time.Time{}
	currentThinkingSignature := ""
	thinkParser := &anthropicThinkTagParser{}
	currentModel := resolvedRequestModelID
	inputTokens := int64(0)
	outputTokens := int64(0)
	cacheReadTokens := int64(0)
	cacheWriteTokens := int64(0)
	usagePresent := false
	cacheReadPresent := false
	cacheWritePresent := false
	finishReason := "message_stop"
	firstEventAt := time.Time{}
	fail := func(streamErr error) error {
		finishedAt = time.Now().UTC()
		recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", currentModel, startedAt, firstEventAt, finishedAt, finishReason, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens, streamErr))
		return streamErr
	}
	flushThinkingCompleted := func() error {
		if thinkingStarted.IsZero() {
			return nil
		}
		duration := int32(time.Since(thinkingStarted).Milliseconds())
		if duration < 0 {
			duration = 0
		}
		thinkingSignature := strings.TrimSpace(currentThinkingSignature)
		thinkingSignatureSource := ""
		if thinkingSignature != "" {
			thinkingSignatureSource = ReasoningSignatureSourceAnthropic
		}
		if err := sink(ModelEvent{
			Kind:                    ModelEventKindThinkingCompleted,
			OccurredAt:              time.Now().UTC(),
			Provider:                "anthropic",
			Model:                   currentModel,
			ThinkingDurationMS:      duration,
			ThinkingSignature:       thinkingSignature,
			ThinkingSignatureSource: thinkingSignatureSource,
		}); err != nil {
			return err
		}
		thinkingStarted = time.Time{}
		currentThinkingSignature = ""
		return nil
	}
	emitTextDelta := func(text string) error {
		if text == "" {
			return nil
		}
		streamIdle.MarkEffectiveContent()
		if err := flushThinkingCompleted(); err != nil {
			return err
		}
		return sink(ModelEvent{
			Kind:       ModelEventKindTextDelta,
			OccurredAt: time.Now().UTC(),
			Provider:   "anthropic",
			Model:      currentModel,
			Text:       text,
		})
	}
	emitThinkingDelta := func(reasoning string) error {
		if reasoning == "" {
			return nil
		}
		streamIdle.MarkEffectiveContent()
		if thinkingStarted.IsZero() {
			thinkingStarted = time.Now()
		}
		return sink(ModelEvent{
			Kind:          ModelEventKindThinkingDelta,
			OccurredAt:    time.Now().UTC(),
			Provider:      "anthropic",
			Model:         currentModel,
			Text:          reasoning,
			ThinkingStyle: agentv1.ThinkingStyle_THINKING_STYLE_DEFAULT,
		})
	}
	emitTaggedTextParts := func(parts []anthropicContentPart) error {
		for _, part := range parts {
			switch part.Kind {
			case anthropicContentPartText:
				if err := emitTextDelta(part.Text); err != nil {
					return err
				}
			case anthropicContentPartReasoning:
				if err := emitThinkingDelta(part.Text); err != nil {
					return err
				}
			case anthropicContentPartThinkingCompleted:
				if err := flushThinkingCompleted(); err != nil {
					return err
				}
			}
		}
		return nil
	}
	flushTaggedTextTail := func() error {
		return emitTaggedTextParts(thinkParser.Flush())
	}
	applyUsage := func(usage anthropicUsage) error {
		flat, err := providerusage.FlattenAnthropicUsage(usage)
		if err != nil {
			return err
		}
		usagePresent = usagePresent || flat.UsagePresent
		if flat.InputPresent {
			inputTokens = flat.InputNonCached
		}
		if flat.OutputPresent {
			outputTokens = flat.OutputTotal
		}
		if flat.CacheReadPresent {
			cacheReadPresent = true
			cacheReadTokens = flat.CacheRead
		}
		if flat.CacheWritePresent {
			cacheWritePresent = true
			cacheWriteTokens = flat.CacheWrite
		}
		return nil
	}
	errorFromEvent := func(event anthropicEvent) error {
		finishReason = "error"
		if event.Error != nil {
			parts := make([]string, 0, 4)
			if value := strings.TrimSpace(event.Error.Type); value != "" {
				parts = append(parts, "type="+value)
			}
			if value := strings.TrimSpace(event.Error.Code); value != "" {
				parts = append(parts, "code="+value)
			}
			if value := strings.TrimSpace(event.RequestID); value != "" {
				parts = append(parts, "request_id="+value)
			}
			if message := strings.TrimSpace(event.Error.Message); message != "" {
				if len(parts) > 0 {
					return fmt.Errorf("anthropic provider error %s: %s", strings.Join(parts, " "), message)
				}
				return fmt.Errorf("anthropic provider error: %s", message)
			}
			if len(parts) > 0 {
				return fmt.Errorf("anthropic provider error %s", strings.Join(parts, " "))
			}
		}
		return fmt.Errorf("anthropic provider error")
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	currentEvent := ""
	dataLines := make([]string, 0, 2)
	flush := func() error {
		if currentEvent == "" || len(dataLines) == 0 {
			dataLines = dataLines[:0]
			return nil
		}
		payloadLine := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		if strings.TrimSpace(payloadLine) == "[DONE]" {
			return nil
		}

		var event anthropicEvent
		if err := json.Unmarshal([]byte(payloadLine), &event); err != nil {
			return err
		}
		if currentEvent == "error" || strings.TrimSpace(event.Type) == "error" {
			return errorFromEvent(event)
		}

		switch currentEvent {
		case "message_start":
			if strings.TrimSpace(event.Message.Model) != "" {
				currentModel = strings.TrimSpace(event.Message.Model)
			}
			if err := applyUsage(event.Message.Usage); err != nil {
				return err
			}
		case "content_block_start":
			if strings.TrimSpace(event.ContentBlock.Type) == "tool_use" {
				if err := flushTaggedTextTail(); err != nil {
					return err
				}
				if err := flushThinkingCompleted(); err != nil {
					return err
				}
				accumulator := &anthropicToolAccumulator{
					CallID: namespaceToolCallID(req.ModelCallID, event.ContentBlock.ID),
					Name:   strings.TrimSpace(event.ContentBlock.Name),
				}
				if !isEmptyAnthropicToolInput(event.ContentBlock.Input) {
					if encoded, err := json.Marshal(event.ContentBlock.Input); err == nil && string(encoded) != "null" {
						_, _ = accumulator.Args.Write(encoded)
					}
				}
				toolBlocks[event.Index] = accumulator
				streamIdle.MarkEffectiveContent()
				if err := emitAnthropicToolProgress(sink, currentModel, accumulator, ""); err != nil {
					return err
				}
			}
		case "content_block_delta":
			if event.Delta.Type == "text_delta" && event.Delta.Text != "" {
				if err := emitTaggedTextParts(thinkParser.Consume(event.Delta.Text)); err != nil {
					return err
				}
			}
			if event.Delta.Type == "thinking_delta" && event.Delta.Thinking != "" {
				if err := emitThinkingDelta(event.Delta.Thinking); err != nil {
					return err
				}
			}
			if event.Delta.Signature != "" {
				currentThinkingSignature = strings.TrimSpace(event.Delta.Signature)
			}
			if event.Delta.Type == "input_json_delta" {
				accumulator := toolBlocks[event.Index]
				if accumulator != nil && event.Delta.PartialJSON != "" {
					_, _ = accumulator.Args.WriteString(event.Delta.PartialJSON)
					streamIdle.MarkEffectiveContent()
					if err := emitAnthropicToolProgress(sink, currentModel, accumulator, event.Delta.PartialJSON); err != nil {
						return err
					}
				}
			}
		case "content_block_stop":
			accumulator := toolBlocks[event.Index]
			if accumulator != nil {
				// 同 openai.go completeTool：脏渠道流产生的无名 tool_use 块无法派发，直接丢弃。
				if strings.TrimSpace(accumulator.Name) == "" {
					delete(toolBlocks, event.Index)
					return nil
				}
				argsJSON, err := completedAnthropicToolArgsJSON(accumulator)
				if err != nil {
					delete(toolBlocks, event.Index)
					return err
				}
				if err := emitAnthropicToolProgress(sink, currentModel, accumulator, ""); err != nil {
					return err
				}
				streamIdle.MarkEffectiveContent()
				if err := sink(ModelEvent{
					Kind:       ModelEventKindToolLikeCompleted,
					OccurredAt: time.Now().UTC(),
					Provider:   "anthropic",
					Model:      currentModel,
					ToolInvocation: &runtimecore.ToolInvocation{
						CallID:   accumulator.CallID,
						ToolName: accumulator.Name,
						ArgsJSON: argsJSON,
					},
				}); err != nil {
					return err
				}
				delete(toolBlocks, event.Index)
				return nil
			}
			if err := flushTaggedTextTail(); err != nil {
				return err
			}
			if err := flushThinkingCompleted(); err != nil {
				return err
			}
		case "message_delta":
			if err := applyUsage(event.Usage); err != nil {
				return err
			}
			if strings.TrimSpace(event.Delta.StopReason) != "" {
				finishReason = strings.TrimSpace(event.Delta.StopReason)
			}
			// 当前 MVP 阶段只在 message_stop 时统一收口，不在这里重复发 turn finished。
			return nil
		case "message_stop":
			if err := flushTaggedTextTail(); err != nil {
				return err
			}
			if err := flushThinkingCompleted(); err != nil {
				return err
			}
			if err := sink(ModelEvent{
				Kind:              ModelEventKindTurnFinished,
				OccurredAt:        time.Now().UTC(),
				Provider:          "anthropic",
				Model:             currentModel,
				InputTokens:       inputTokens,
				OutputTokens:      outputTokens,
				CacheReadTokens:   cacheReadTokens,
				CacheWriteTokens:  cacheWriteTokens,
				UsagePresent:      usagePresent,
				CacheReadPresent:  cacheReadPresent,
				CacheWritePresent: cacheWritePresent,
				CacheDiagnostics:  cacheDiagnosticsWithUsage(cacheDiagnostics, cacheReadPresent, cacheReadTokens),
				FinishReason:      finishReason,
			}); err != nil {
				return err
			}
		}
		return nil
	}

	for scanner.Scan() {
		rawLine := scanner.Text()
		_, _ = appendLLMResponseArtifact(req, rawLine+"\n")
		line := strings.TrimSpace(rawLine)
		if line == "" {
			if err := flush(); err != nil {
				return fail(err)
			}
			currentEvent = ""
			continue
		}
		if firstEventAt.IsZero() {
			firstEventAt = time.Now().UTC()
		}
		if strings.HasPrefix(line, "event:") {
			currentEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := flush(); err != nil {
		return fail(err)
	}
	if err := scanner.Err(); err != nil {
		if idleErr := streamIdle.Err(); idleErr != nil {
			return fail(idleErr)
		}
		return fail(err)
	}
	if err := flushTaggedTextTail(); err != nil {
		return fail(err)
	}
	if err := flushThinkingCompleted(); err != nil {
		return fail(err)
	}
	finishedAt = time.Now().UTC()
	recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "anthropic", currentModel, startedAt, firstEventAt, finishedAt, finishReason, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens, nil))
	return nil
}

func anthropicTrailingTagPrefixLength(text string, tag string) int {
	maxLen := len(text)
	if len(tag)-1 < maxLen {
		maxLen = len(tag) - 1
	}
	for size := maxLen; size > 0; size-- {
		if strings.HasSuffix(text, tag[:size]) {
			return size
		}
	}
	return 0
}

func anthropicEphemeralCacheControl() map[string]any {
	return map[string]any{"type": "ephemeral"}
}

type anthropicCacheFrontier struct {
	CanonicalBodyHash       string   `json:"canonical_body_hash,omitempty"`
	FrontierHash            string   `json:"frontier_hash,omitempty"`
	FrontierPath            string   `json:"frontier_path,omitempty"`
	BreakpointPositions     []string `json:"breakpoint_positions,omitempty"`
	BreakpointCount         int      `json:"breakpoint_count,omitempty"`
	ExpectedCacheRead       bool     `json:"expected_cache_read,omitempty"`
	PreviousFrontierMatched bool     `json:"previous_frontier_matched,omitempty"`
}

func buildAnthropicCacheFrontier(canonicalBody map[string]any, stableMessageCount int) anthropicCacheFrontier {
	positions := anthropicCacheBreakpointPositions(canonicalBody, stableMessageCount)
	frontierPath := ""
	if stableMessageCount > 0 {
		frontierPath = anthropicMessageCacheBreakpointPath(canonicalBody, stableMessageCount)
	}
	if frontierPath == "" && len(positions) > 0 {
		frontierPath = positions[len(positions)-1]
	}
	return anthropicCacheFrontier{
		FrontierPath:        frontierPath,
		BreakpointPositions: positions,
	}
}

func hashAnthropicCacheFrontier(canonicalBody map[string]any, frontier anthropicCacheFrontier) anthropicCacheFrontier {
	frontier.CanonicalBodyHash = anthropicCanonicalHash(canonicalBody)
	if frontier.FrontierPath != "" {
		frontier.FrontierHash = anthropicCanonicalPrefixHash(canonicalBody, frontier.FrontierPath)
	}
	frontier.BreakpointCount = len(frontier.BreakpointPositions)
	return frontier
}

func anthropicCacheBreakpointPositions(body map[string]any, stableMessageCount int) []string {
	positions := make([]string, 0, 4)
	if tools, ok := body["tools"].([]anthropicTool); ok && len(tools) > 0 {
		positions = append(positions, fmt.Sprintf("tools[%d]", len(tools)-1))
	} else if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
		positions = append(positions, fmt.Sprintf("tools[%d]", len(tools)-1))
	}
	if system, ok := body["system"].([]map[string]any); ok && len(system) > 0 {
		positions = append(positions, fmt.Sprintf("system[%d]", len(system)-1))
	} else if system, ok := body["system"].([]any); ok && len(system) > 0 {
		positions = append(positions, fmt.Sprintf("system[%d]", len(system)-1))
	}
	if stableMessageCount > 0 {
		if path := anthropicMessageCacheBreakpointPath(body, stableMessageCount); path != "" {
			positions = append(positions, path)
		}
	}
	if path := anthropicMessageCacheBreakpointPath(body, anthropicBodyMessageCount(body)); path != "" {
		positions = append(positions, path)
	}
	return dedupeAnthropicCacheBreakpointPositions(positions)
}

func dedupeAnthropicCacheBreakpointPositions(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func anthropicBodyMessageCount(body map[string]any) int {
	messages, ok := body["messages"].([]anthropicMessage)
	if ok {
		return len(messages)
	}
	genericMessages, ok := body["messages"].([]any)
	if ok {
		return len(genericMessages)
	}
	return 0
}

func anthropicMessageCacheBreakpointPath(body map[string]any, messageCount int) string {
	messages, ok := anthropicMessagesFromBody(body)
	if !ok || len(messages) == 0 || messageCount <= 0 {
		return ""
	}
	if messageCount > len(messages) {
		messageCount = len(messages)
	}
	for messageIndex := messageCount - 1; messageIndex >= 0; messageIndex-- {
		message := messages[messageIndex]
		for blockIndex := len(message.Content) - 1; blockIndex >= 0; blockIndex-- {
			if isAnthropicCacheableBlock(message.Content[blockIndex]) {
				return fmt.Sprintf("messages[%d].content[%d]", messageIndex, blockIndex)
			}
		}
	}
	return ""
}

func anthropicMessagesFromBody(body map[string]any) ([]anthropicMessage, bool) {
	messages, ok := body["messages"].([]anthropicMessage)
	if ok {
		return messages, true
	}
	genericMessages, ok := body["messages"].([]any)
	if !ok {
		return nil, false
	}
	messages = make([]anthropicMessage, 0, len(genericMessages))
	for _, item := range genericMessages {
		messageMap, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		contentItems, ok := messageMap["content"].([]any)
		if !ok {
			return nil, false
		}
		content := make([]map[string]any, 0, len(contentItems))
		for _, contentItem := range contentItems {
			block, ok := contentItem.(map[string]any)
			if !ok {
				return nil, false
			}
			content = append(content, block)
		}
		messages = append(messages, anthropicMessage{
			Role:    strings.TrimSpace(anthropicStringValue(messageMap["role"])),
			Content: content,
		})
	}
	return messages, true
}

func applyAnthropicCacheBreakpoints(body map[string]any, positions []string) {
	for _, position := range positions {
		applyAnthropicCacheBreakpoint(body, position)
	}
}

func applyAnthropicCacheBreakpoint(body map[string]any, position string) {
	position = strings.TrimSpace(position)
	if strings.HasPrefix(position, "tools[") {
		index, ok := parseAnthropicBracketIndex(position, "tools")
		if !ok {
			return
		}
		tools, ok := body["tools"].([]any)
		if !ok || index < 0 || index >= len(tools) {
			return
		}
		tool, ok := tools[index].(map[string]any)
		if !ok {
			return
		}
		tool["cache_control"] = anthropicEphemeralCacheControl()
		return
	}
	if strings.HasPrefix(position, "system[") {
		index, ok := parseAnthropicBracketIndex(position, "system")
		if !ok {
			return
		}
		system, ok := body["system"].([]any)
		if !ok || index < 0 || index >= len(system) {
			return
		}
		block, ok := system[index].(map[string]any)
		if !ok {
			return
		}
		block["cache_control"] = anthropicEphemeralCacheControl()
		return
	}
	messageIndex, blockIndex, ok := parseAnthropicMessageBlockPath(position)
	if !ok {
		return
	}
	messages, ok := body["messages"].([]any)
	if !ok || messageIndex < 0 || messageIndex >= len(messages) {
		return
	}
	message, ok := messages[messageIndex].(map[string]any)
	if !ok {
		return
	}
	content, ok := message["content"].([]any)
	if !ok || blockIndex < 0 || blockIndex >= len(content) {
		return
	}
	block, ok := content[blockIndex].(map[string]any)
	if !ok {
		return
	}
	block["cache_control"] = anthropicEphemeralCacheControl()
}

func parseAnthropicBracketIndex(position string, prefix string) (int, bool) {
	start := prefix + "["
	if !strings.HasPrefix(position, start) || !strings.HasSuffix(position, "]") {
		return 0, false
	}
	value, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(position, start), "]"))
	return value, err == nil
}

func parseAnthropicMessageBlockPath(position string) (int, int, bool) {
	const messagePrefix = "messages["
	const contentPrefix = "].content["
	if !strings.HasPrefix(position, messagePrefix) || !strings.HasSuffix(position, "]") {
		return 0, 0, false
	}
	rest := strings.TrimPrefix(position, messagePrefix)
	parts := strings.Split(rest, contentPrefix)
	if len(parts) != 2 {
		return 0, 0, false
	}
	messageIndex, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	blockIndex, err := strconv.Atoi(strings.TrimSuffix(parts[1], "]"))
	if err != nil {
		return 0, 0, false
	}
	return messageIndex, blockIndex, true
}

func annotateAnthropicRequestKnobs(requestKnobs map[string]any, canonicalBody map[string]any, frontier anthropicCacheFrontier, current cacheIdentity) map[string]any {
	if len(requestKnobs) == 0 {
		requestKnobs = map[string]any{}
	}
	previousHash := previousCacheFrontierHash(requestKnobs)
	previousPath := previousCacheFrontierPath(requestKnobs)
	previous := previousCacheIdentity(requestKnobs)
	currentPreviousFrontierHash := ""
	if previousPath != "" {
		currentPreviousFrontierHash = anthropicCanonicalPrefixHash(canonicalBody, previousPath)
	}
	domainMatched := previous.DomainID != "" && previous.DomainID == current.DomainID
	frontier.PreviousFrontierMatched = domainMatched && previousHash != "" && currentPreviousFrontierHash == previousHash
	resetReason := cacheResetReason(previousHash, previousPath, previous, current, currentPreviousFrontierHash)
	frontier.ExpectedCacheRead = frontier.PreviousFrontierMatched && frontier.BreakpointCount > 0 && resetReason == ""
	requestKnobs["cache_frontier"] = map[string]any{
		"canonical_body_hash":          frontier.CanonicalBodyHash,
		"frontier_hash":                frontier.FrontierHash,
		"frontier_path":                frontier.FrontierPath,
		"cache_domain_id":              current.DomainID,
		"cache_route_id":               current.RouteID,
		"cache_policy":                 current.Policy,
		"provider":                     current.Provider,
		"resolved_channel_id":          current.ChannelID,
		"resolved_model_id":            current.ModelID,
		"endpoint":                     current.Endpoint,
		"reset_reason":                 resetReason,
		"breakpoint_positions":         append([]string(nil), frontier.BreakpointPositions...),
		"breakpoint_count":             frontier.BreakpointCount,
		"expected_cache_read":          frontier.ExpectedCacheRead,
		"previous_frontier_matched":    frontier.PreviousFrontierMatched,
		"previous_frontier_hash":       previousHash,
		"previous_frontier_path":       previousPath,
		"previous_cache_domain_id":     previous.DomainID,
		"previous_cache_route_id":      previous.RouteID,
		"previous_resolved_channel_id": previous.ChannelID,
		"previous_model_id":            previous.ModelID,
		"previous_endpoint":            previous.Endpoint,
		"previous_cache_policy":        previous.Policy,
		"cache_domain_matched":         domainMatched,
		"current_previous_prefix_hash": currentPreviousFrontierHash,
	}
	return requestKnobs
}

type cacheIdentity struct {
	Provider  string
	ChannelID string
	RouteID   string
	Endpoint  string
	ModelID   string
	Policy    string
	DomainID  string
}

func previousCacheIdentity(requestKnobs map[string]any) cacheIdentity {
	return cacheIdentity{
		Provider:  previousCacheFrontierValue(requestKnobs, "provider"),
		ChannelID: previousCacheFrontierValue(requestKnobs, "resolved_channel_id"),
		RouteID:   previousCacheFrontierValue(requestKnobs, "cache_route_id"),
		Endpoint:  previousCacheFrontierValue(requestKnobs, "endpoint"),
		ModelID:   previousCacheFrontierValue(requestKnobs, "model"),
		Policy:    previousCacheFrontierValue(requestKnobs, "cache_policy"),
		DomainID:  previousCacheFrontierValue(requestKnobs, "cache_domain_id"),
	}
}

func cacheResetReason(previousHash string, previousPath string, previous cacheIdentity, current cacheIdentity, currentPreviousFrontierHash string) string {
	different := func(left string, right string) bool {
		return strings.TrimSpace(left) != "" && strings.TrimSpace(left) != strings.TrimSpace(right)
	}
	switch {
	case strings.TrimSpace(previousHash) == "":
		return "no_previous_frontier"
	case different(previous.Provider, current.Provider):
		return "provider_changed"
	case different(previous.Endpoint, current.Endpoint):
		return "endpoint_changed"
	case different(previous.ModelID, current.ModelID):
		return "model_changed"
	case different(previous.Policy, current.Policy):
		return "cache_policy_changed"
	case different(previous.RouteID, current.RouteID):
		return "cache_route_changed"
	case different(previous.ChannelID, current.ChannelID):
		return "channel_or_account_changed"
	case strings.TrimSpace(previous.DomainID) == "":
		return "previous_cache_domain_unknown"
	case strings.TrimSpace(previous.DomainID) != strings.TrimSpace(current.DomainID):
		return "cache_domain_changed"
	case strings.TrimSpace(previousPath) == "":
		return "previous_frontier_path_missing"
	case strings.TrimSpace(currentPreviousFrontierHash) != strings.TrimSpace(previousHash):
		return "stable_prefix_changed"
	default:
		return ""
	}
}

func previousCacheFrontierHash(requestKnobs map[string]any) string {
	if len(requestKnobs) == 0 {
		return ""
	}
	value := strings.TrimSpace(anthropicStringValue(requestKnobs["previous_cache_frontier_hash"]))
	if value != "" {
		return value
	}
	return previousCacheFrontierValue(requestKnobs, "frontier_hash")
}

func previousCacheFrontierPath(requestKnobs map[string]any) string {
	return previousCacheFrontierValue(requestKnobs, "frontier_path")
}

func previousCacheFrontierValue(requestKnobs map[string]any, key string) string {
	if len(requestKnobs) == 0 {
		return ""
	}
	previous, ok := requestKnobs["previous_cache_frontier"].(map[string]any)
	if !ok {
		return ""
	}
	return strings.TrimSpace(anthropicStringValue(previous[key]))
}

func anthropicStringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case fmt.Stringer:
		return typed.String()
	default:
		return ""
	}
}

func anthropicCanonicalHash(value any) string {
	payload, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])[:16]
}

func anthropicCanonicalPrefixHash(body map[string]any, frontierPath string) string {
	prefix := cloneRequestBodyOverride(body)
	if strings.TrimSpace(frontierPath) == "" {
		clearAnthropicCacheControls(prefix)
		return anthropicCanonicalHash(prefix)
	}
	if !trimAnthropicBodyAfterFrontier(prefix, frontierPath) {
		return ""
	}
	clearAnthropicCacheControls(prefix)
	return anthropicCanonicalHash(prefix)
}

func clearAnthropicCacheControls(value any) {
	switch item := value.(type) {
	case map[string]any:
		delete(item, "cache_control")
		for _, child := range item {
			clearAnthropicCacheControls(child)
		}
	case []any:
		for _, child := range item {
			clearAnthropicCacheControls(child)
		}
	}
}

func trimAnthropicBodyAfterFrontier(body map[string]any, frontierPath string) bool {
	for _, field := range []string{"tools", "system"} {
		if !strings.HasPrefix(frontierPath, field+"[") {
			continue
		}
		index, ok := parseAnthropicBracketIndex(frontierPath, field)
		items, itemsOK := body[field].([]any)
		if !ok || !itemsOK || index < 0 || index >= len(items) {
			return false
		}
		body[field] = items[:index+1]
		delete(body, "messages")
		if field == "tools" {
			delete(body, "system")
		}
		return true
	}
	messageIndex, blockIndex, ok := parseAnthropicMessageBlockPath(frontierPath)
	if !ok {
		return false
	}
	messages, ok := body["messages"].([]any)
	if !ok || messageIndex < 0 || messageIndex >= len(messages) {
		return false
	}
	messages = messages[:messageIndex+1]
	message, ok := messages[messageIndex].(map[string]any)
	if !ok {
		return false
	}
	content, ok := message["content"].([]any)
	if !ok || blockIndex < 0 || blockIndex >= len(content) {
		return false
	}
	message["content"] = content[:blockIndex+1]
	body["messages"] = messages
	return true
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
}

func anthropicFinalStableMessageCount(body map[string]any, stableMessages []anthropicMessage) (int, string) {
	if len(stableMessages) == 0 {
		return 0, "empty_stable_provider_snapshot"
	}
	fullMessages, ok := anthropicMessagesFromBody(body)
	if !ok {
		return 0, "final_messages_unreadable"
	}
	if len(stableMessages) > len(fullMessages) {
		return 0, "stable_provider_snapshot_longer_than_full"
	}
	for index := range stableMessages {
		if !anthropicCanonicalEqual(stableMessages[index], fullMessages[index]) {
			return 0, fmt.Sprintf("provider_message_mismatch_at_%d", index)
		}
	}
	return len(stableMessages), "verified"
}

func anthropicCanonicalEqual(left any, right any) bool {
	leftPayload, leftErr := json.Marshal(left)
	rightPayload, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftPayload, rightPayload)
}

func applyAnthropicMessageCacheBreakpoints(messages []anthropicMessage, stableMessageCountOverride ...int) {
	if len(stableMessageCountOverride) == 0 || len(messages) == 0 {
		return
	}
	stableMessageCount := stableMessageCountOverride[0]
	if stableMessageCount > 0 {
		applyAnthropicMessageCacheBreakpointAt(messages, stableMessageCount)
	}
	if len(messages) > stableMessageCount {
		applyAnthropicMessageCacheBreakpointAt(messages, len(messages))
	}
}

func applyAnthropicMessageCacheBreakpointAt(messages []anthropicMessage, messageCount int) {
	if len(messages) == 0 || messageCount <= 0 {
		return
	}
	if messageCount > len(messages) {
		messageCount = len(messages)
	}
	for messageIndex := messageCount - 1; messageIndex >= 0; messageIndex-- {
		message := messages[messageIndex]
		for blockIndex := len(message.Content) - 1; blockIndex >= 0; blockIndex-- {
			block := message.Content[blockIndex]
			if !isAnthropicCacheableBlock(block) {
				continue
			}
			block["cache_control"] = anthropicEphemeralCacheControl()
			return
		}
	}
}

func isAnthropicCacheableBlock(block map[string]any) bool {
	if len(block) == 0 {
		return false
	}
	switch strings.TrimSpace(anthropicStringField(block, "type")) {
	case contentPartTypeText:
		return strings.TrimSpace(anthropicStringField(block, "text")) != ""
	case "tool_result":
		// content 既可能是字符串，也可能是 content block 数组（Read 读到图片时）。
		switch content := block["content"].(type) {
		case string:
			return strings.TrimSpace(content) != ""
		case []map[string]any:
			return len(content) > 0
		case []any:
			return len(content) > 0
		default:
			return false
		}
	case "tool_use":
		return strings.TrimSpace(anthropicStringField(block, "id")) != "" && strings.TrimSpace(anthropicStringField(block, "name")) != ""
	default:
		return false
	}
}

// anthropicThinkingCarrier 记录请求内最近一个有 reasoning+signature 的 assistant 轮次。
// thinking 模式下上游要求每个 assistant 轮次都回传 thinking 块；当某轮次（如 DeepSeek
// adaptive thinking 跳过思考的 tool-call 轮次）没有 reasoning 时，用 carrier 的
// thinking+signature 兜底，避免上游 "thinking must be passed back" 400。
type anthropicThinkingCarrier struct {
	reasoning string
	signature string
}

func normalizeAnthropicProviderMessages(input []Message, thinkingEnabled bool, relocateImages bool) ([]string, []anthropicMessage, error) {
	systemParts := make([]string, 0, len(input))
	messages := make([]anthropicMessage, 0, len(input))
	pendingToolResults := make([]map[string]any, 0, 2)
	var thinkingCarrier *anthropicThinkingCarrier
	flushToolResults := func() {
		if len(pendingToolResults) == 0 {
			return
		}
		messages = append(messages, anthropicMessage{
			Role:    "user",
			Content: append([]map[string]any(nil), pendingToolResults...),
		})
		pendingToolResults = pendingToolResults[:0]
	}

	for _, message := range input {
		role := strings.TrimSpace(message.Role)
		switch role {
		case "system":
			if hasImageContentParts(message.ContentParts) {
				return nil, nil, fmt.Errorf("anthropic system message does not support image content")
			}
			content := message.Content
			if strings.TrimSpace(content) == "" && len(message.ContentParts) > 0 {
				content = collapseTextContentParts(message.ContentParts)
			}
			if strings.TrimSpace(content) != "" {
				systemParts = append(systemParts, content)
			}
		case "tool":
			toolUseID := providerToolCallID(message.ToolCallID)
			if toolUseID == "" {
				return nil, nil, fmt.Errorf("anthropic tool message requires tool_call_id")
			}
			// 工具结果带图片时必须发 content block 数组，否则模型只能看到
			// "read binary bytes=N" 这行摘要，图片内容根本进不了请求。
			var content any = message.Content
			if hasImageContentParts(message.ContentParts) {
				contentBlocks, err := anthropicContentBlocks(message)
				if err != nil {
					return nil, nil, err
				}
				content = contentBlocks
			}
			pendingToolResults = append(pendingToolResults, map[string]any{
				"type":        "tool_result",
				"tool_use_id": toolUseID,
				"content":     content,
			})
		case "user", "assistant":
			flushToolResults()
			if thinkingEnabled && role == "assistant" {
				if reasoning := strings.TrimSpace(message.ReasoningContent); reasoning != "" {
					thinkingCarrier = &anthropicThinkingCarrier{
						reasoning: reasoning,
						signature: anthropicThinkingSignature(message),
					}
				}
			}
			contentBlocks, err := anthropicProviderContentBlocks(message, thinkingEnabled, thinkingCarrier)
			if err != nil {
				return nil, nil, err
			}
			blocks := make([]map[string]any, 0, len(contentBlocks)+len(message.ToolCalls))
			blocks = append(blocks, contentBlocks...)
			if role == "assistant" {
				for _, toolCall := range message.ToolCalls {
					inputJSON, err := decodeAnthropicToolInput(toolCall.Function.Arguments)
					if err != nil {
						return nil, nil, err
					}
					blocks = append(blocks, map[string]any{
						"type":  "tool_use",
						"id":    providerToolCallID(toolCall.ID),
						"name":  strings.TrimSpace(toolCall.Function.Name),
						"input": inputJSON,
					})
				}
			}
			if len(blocks) == 0 {
				continue
			}
			if role == "assistant" && mergeAnthropicAssistantToolUseWithPrevious(&messages, message, blocks) {
				continue
			}
			messages = append(messages, anthropicMessage{
				Role:    role,
				Content: blocks,
			})
		default:
			flushToolResults()
			if strings.TrimSpace(message.Content) == "" {
				continue
			}
			messages = append(messages, anthropicMessage{
				Role: "user",
				Content: []map[string]any{{
					"type": "text",
					"text": message.Content,
				}},
			})
		}
	}
	flushToolResults()
	if relocateImages {
		messages = relocateAnthropicImagesToLastUserMessage(messages)
	}
	return systemParts, messages, nil
}

// relocateAnthropicImagesToLastUserMessage 把所有 user 消息里的 image 块搬运到最后一条 user 消息的末尾。
//
// 背景：部分第三方中转站（如 Bedrock 代理）在 Anthropic→上游 的消息转换中，
// 会丢弃「后面还跟着大量文本/消息」的非末尾图片块。将图片统一移动到末条 user 消息
// 可规避该问题，同时保留图片信息本身。
//
// 数据流演变：
//
//	[user_info] [query + IMG] [reminder] [reminder] [current_request]
//	→ [user_info] [query] [reminder] [reminder] [current_request + IMG]
//
// 搬运后若某条 user 消息 content 变空，则丢弃该消息，避免 Anthropic 拒绝空内容消息。
func relocateAnthropicImagesToLastUserMessage(messages []anthropicMessage) []anthropicMessage {
	lastUserIndex := -1
	for index := len(messages) - 1; index >= 0; index-- {
		if strings.TrimSpace(messages[index].Role) == "user" {
			lastUserIndex = index
			break
		}
	}
	if lastUserIndex < 0 {
		return messages
	}

	relocated := make([]map[string]any, 0, 2)
	for index := 0; index < len(messages); index++ {
		if index == lastUserIndex || strings.TrimSpace(messages[index].Role) != "user" {
			continue
		}
		kept := make([]map[string]any, 0, len(messages[index].Content))
		for _, block := range messages[index].Content {
			if isAnthropicImageBlock(block) {
				relocated = append(relocated, block)
				continue
			}
			kept = append(kept, block)
		}
		messages[index].Content = kept
	}
	if len(relocated) == 0 {
		return messages
	}
	messages[lastUserIndex].Content = append(messages[lastUserIndex].Content, relocated...)

	compacted := make([]anthropicMessage, 0, len(messages))
	for index, message := range messages {
		if index != lastUserIndex && strings.TrimSpace(message.Role) == "user" && len(message.Content) == 0 {
			continue
		}
		compacted = append(compacted, message)
	}
	return compacted
}

func isAnthropicImageBlock(block map[string]any) bool {
	return strings.TrimSpace(anthropicStringField(block, "type")) == "image"
}

func anthropicProviderContentBlocks(message Message, thinkingEnabled bool, carrier *anthropicThinkingCarrier) ([]map[string]any, error) {
	blocks, err := anthropicContentBlocks(message)
	if err != nil {
		return nil, err
	}
	if !shouldIncludeAnthropicThinkingBlock(message, thinkingEnabled) {
		return blocks, nil
	}

	reasoning := strings.TrimSpace(message.ReasoningContent)
	signature := anthropicThinkingSignature(message)
	if reasoning == "" && carrier != nil {
		reasoning = carrier.reasoning
		signature = carrier.signature
	}
	thinkingBlock := map[string]any{
		"type":     "thinking",
		"thinking": reasoning,
	}
	if signature != "" {
		thinkingBlock["signature"] = signature
	}
	return append([]map[string]any{thinkingBlock}, blocks...), nil
}

func mergeAnthropicAssistantToolUseWithPrevious(messages *[]anthropicMessage, message Message, blocks []map[string]any) bool {
	if messages == nil || len(*messages) == 0 {
		return false
	}
	if strings.TrimSpace(message.Role) != "assistant" || len(message.ToolCalls) == 0 {
		return false
	}
	if strings.TrimSpace(message.Content) != "" || len(message.ContentParts) > 0 {
		return false
	}
	last := &(*messages)[len(*messages)-1]
	if strings.TrimSpace(last.Role) != "assistant" {
		return false
	}
	// Responses 的加密推理在 Anthropic 没有对应形态：历史里只因它而拆成几条的同轮调用要并回一条，
	// 否则请求里会出现连续的 assistant 消息。
	if !carriesOpenAIResponsesReasoning(message) {
		reasoning := strings.TrimSpace(message.ReasoningContent)
		if reasoning == "" || !anthropicMessageHasLeadingThinking(*last, reasoning, anthropicThinkingSignature(message)) {
			return false
		}
	}
	toolUseBlocks := make([]map[string]any, 0, len(blocks))
	for _, block := range blocks {
		if strings.TrimSpace(anthropicStringField(block, "type")) == "thinking" {
			continue
		}
		toolUseBlocks = append(toolUseBlocks, block)
	}
	if len(toolUseBlocks) == 0 {
		return false
	}
	last.Content = append(last.Content, toolUseBlocks...)
	return true
}

func carriesOpenAIResponsesReasoning(message Message) bool {
	return strings.TrimSpace(message.ReasoningSignature) != "" &&
		strings.TrimSpace(message.ReasoningSignatureSource) == ReasoningSignatureSourceOpenAIResponses
}

func anthropicMessageHasLeadingThinking(message anthropicMessage, reasoning string, signature string) bool {
	if len(message.Content) == 0 {
		return false
	}
	first := message.Content[0]
	if strings.TrimSpace(anthropicStringField(first, "type")) != "thinking" {
		return false
	}
	return strings.TrimSpace(anthropicStringField(first, "thinking")) == reasoning && strings.TrimSpace(anthropicStringField(first, "signature")) == signature
}

func anthropicThinkingSignature(message Message) string {
	signature := strings.TrimSpace(message.ReasoningSignature)
	if signature == "" {
		return ""
	}
	source := strings.TrimSpace(message.ReasoningSignatureSource)
	if source == "" || source == ReasoningSignatureSourceAnthropic {
		return signature
	}
	return ""
}

func anthropicStringField(payload map[string]any, key string) string {
	if len(payload) == 0 || strings.TrimSpace(key) == "" {
		return ""
	}
	value, ok := payload[key]
	if !ok {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		return ""
	}
	return text
}

func shouldIncludeAnthropicThinkingBlock(message Message, thinkingEnabled bool) bool {
	if !thinkingEnabled {
		return false
	}
	if strings.TrimSpace(message.Role) != "assistant" {
		return false
	}
	return true
}

func decodeAnthropicToolInput(arguments string) (any, error) {
	trimmed := strings.TrimSpace(arguments)
	if trimmed == "" {
		return map[string]any{}, nil
	}
	var value any
	if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
		return nil, fmt.Errorf("decode anthropic tool input failed: %w", err)
	}
	return value, nil
}

func completedAnthropicToolArgsJSON(accumulator *anthropicToolAccumulator) ([]byte, error) {
	if accumulator == nil {
		return []byte("{}"), nil
	}
	trimmed := strings.TrimSpace(accumulator.Args.String())
	if trimmed == "" {
		return []byte("{}"), nil
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
		toolName := strings.TrimSpace(accumulator.Name)
		if toolName == "" {
			toolName = "tool"
		}
		return nil, fmt.Errorf("anthropic returned incomplete or malformed tool input for %s: %w", toolName, err)
	}
	if value == nil {
		toolName := strings.TrimSpace(accumulator.Name)
		if toolName == "" {
			toolName = "tool"
		}
		return nil, fmt.Errorf("anthropic returned non-object tool input for %s", toolName)
	}
	return []byte(trimmed), nil
}

func buildAnthropicThinkingConfig(req StreamRequest) map[string]any {
	if normalizeRuntimeThinkingEffort(req.ThinkingEffort) == "disabled" {
		return map[string]any{
			"type": "disabled",
		}
	}
	if strings.TrimSpace(req.AnthropicThinkingEffort) == "" {
		return nil
	}
	return map[string]any{
		"type":    "adaptive",
		"display": "summarized",
	}
}

// anthropicThinkingBlocksExpected 判断上游是否会要求回传 thinking 块。
// 注意 buildAnthropicThinkingConfig 在「显式关闭推理」时返回 {"type":"disabled"}（非 nil），
// 因此不能用 thinkingConfig != nil 判断：那样会给关闭推理的会话也塞进空 thinking 块，
// 与 body 里的 thinking:{type:"disabled"} 冲突，触发上游 400，而
// anthropicThinkingDisableFallbackBody 只清 body 字段、不清消息里的块，重试同样 400。
func anthropicThinkingBlocksExpected(thinkingConfig map[string]any) bool {
	if thinkingConfig == nil {
		return false
	}
	return strings.TrimSpace(anthropicStringValue(thinkingConfig["type"])) != "disabled"
}

// applyAnthropicThinkingConfig 在请求体构造完成后（含 RequestBodyOverride 路径）无条件调用，
// 与 openai.go 的 applyOpenAIThinkingDisable 对称。它把 thinking 配置写入 body 并在 disabled
// 时清理与之冲突的字段，确保两条构造路径行为一致：
//   - disabled: 强制 thinking:{type:"disabled"}，删除 output_config / 残留 thinking adaptive 配置，
//     记录 thinking_disabled_provider_param=thinking.type knob
//   - adaptive: 按 AnthropicThinkingEffort 写 thinking:{type:adaptive,display:summarized} + output_config
//
// 在 override 路径下，上层若已在 override body 里塞了 thinking/output_config，disabled 时会被正确覆盖。
func applyAnthropicThinkingConfig(body map[string]any, req StreamRequest) {
	if len(body) == 0 {
		return
	}
	if normalizeRuntimeThinkingEffort(req.ThinkingEffort) != "disabled" {
		if strings.TrimSpace(req.AnthropicThinkingEffort) == "" {
			return
		}
		body["thinking"] = map[string]any{
			"type":    "adaptive",
			"display": "summarized",
		}
		body["output_config"] = buildAnthropicOutputConfig(req)
		return
	}
	body["thinking"] = map[string]any{"type": "disabled"}
	delete(body, "output_config")
	setRequestKnob(req, "thinking_disabled_provider_param", "thinking.type")
}

func buildAnthropicOutputConfig(req StreamRequest) map[string]any {
	return map[string]any{
		"effort": anthropicThinkingEffort(req),
	}
}

// applyAnthropicBetaHeaders 按生效上下文窗口决定是否申请 1M 上下文 beta。
//
// 已存在的 anthropic-beta 值会被保留并追加，避免覆盖用户自定义请求头。
func applyAnthropicBetaHeaders(httpReq *http.Request, modelID string, contextWindowTokens int) {
	if httpReq == nil {
		return
	}
	betaHeaders := modelcaps.AnthropicBetaHeaders(modelID, contextWindowTokens)
	if len(betaHeaders) == 0 {
		return
	}
	existing := strings.TrimSpace(httpReq.Header.Get("anthropic-beta"))
	present := make(map[string]struct{}, len(betaHeaders)+1)
	values := make([]string, 0, len(betaHeaders)+1)
	for _, item := range strings.Split(existing, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		present[trimmed] = struct{}{}
		values = append(values, trimmed)
	}
	for _, item := range betaHeaders {
		if _, exists := present[item]; exists {
			continue
		}
		present[item] = struct{}{}
		values = append(values, item)
	}
	if len(values) == 0 {
		return
	}
	httpReq.Header.Set("anthropic-beta", strings.Join(values, ","))
}

// anthropicThinkingDisableFallbackBody 在「显式关闭推理被上游 400 拒绝」时，
// 返回去掉 thinking 字段的等价请求体。
//
// 只针对 400 回退：401/403/429 属于鉴权与配额问题，重试无意义且会放大副作用。
func anthropicThinkingDisableFallbackBody(body map[string]any, req StreamRequest, statusCode int) (map[string]any, bool) {
	if len(body) == 0 || statusCode != http.StatusBadRequest {
		return nil, false
	}
	if normalizeRuntimeThinkingEffort(req.ThinkingEffort) != "disabled" {
		return nil, false
	}
	thinking, ok := body["thinking"].(map[string]any)
	if !ok || strings.TrimSpace(anthropicStringValue(thinking["type"])) != "disabled" {
		return nil, false
	}
	fallback := cloneRequestBodyOverride(body)
	delete(fallback, "thinking")
	delete(fallback, "output_config")
	return fallback, true
}

func anthropicThinkingEffort(req StreamRequest) string {
	switch strings.ToLower(strings.TrimSpace(req.AnthropicThinkingEffort)) {
	case "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(req.AnthropicThinkingEffort))
	default:
		return "xhigh"
	}
}

func emitAnthropicToolProgress(
	sink func(ModelEvent) error,
	model string,
	accumulator *anthropicToolAccumulator,
	argsTextDelta string,
) error {
	if accumulator == nil {
		return nil
	}
	toolName := strings.TrimSpace(accumulator.Name)
	if toolName == "CreatePlan" {
		return emitCreatePlanToolProgress(
			sink,
			"anthropic",
			model,
			accumulator.CallID,
			accumulator.Args.String(),
			argsTextDelta,
			&accumulator.LastCreatePlanSnapshot,
		)
	}
	if toolName != "Write" && toolName != "PatchEdit" {
		return nil
	}

	rawArgs := accumulator.Args.String()
	path, pathFound, pathComplete := extractJSONStringFieldPrefix(rawArgs, "path")
	if !pathFound {
		path, pathFound, pathComplete = extractJSONStringFieldPrefix(rawArgs, "file_path")
	}
	if pathFound && pathComplete {
		trimmedPath := strings.TrimSpace(path)
		if trimmedPath != "" {
			pathChanged := trimmedPath != accumulator.LastEmittedPath
			accumulator.LastEmittedPath = trimmedPath
			if toolName == "PatchEdit" && pathChanged {
				if err := sink(ModelEvent{
					Kind:       ModelEventKindPartialToolCall,
					OccurredAt: time.Now().UTC(),
					Provider:   "anthropic",
					Model:      model,
					ToolCallID: strings.TrimSpace(accumulator.CallID),
					ToolCall: &agentv1.ToolCall{
						Tool: &agentv1.ToolCall_EditToolCall{
							EditToolCall: &agentv1.EditToolCall{
								Args: &agentv1.EditArgs{Path: trimmedPath},
							},
						},
					},
				}); err != nil {
					return err
				}
			}
			if toolName == "Write" && pathChanged {
				if err := sink(ModelEvent{
					Kind:          ModelEventKindPartialToolCall,
					OccurredAt:    time.Now().UTC(),
					Provider:      "anthropic",
					Model:         model,
					ToolCallID:    strings.TrimSpace(accumulator.CallID),
					ArgsTextDelta: argsTextDelta,
					ToolCall: &agentv1.ToolCall{
						Tool: &agentv1.ToolCall_EditToolCall{
							EditToolCall: &agentv1.EditToolCall{
								Args: &agentv1.EditArgs{Path: trimmedPath},
							},
						},
					},
				}); err != nil {
					return err
				}
			}
		}
	}
	streamContent, streamFound := extractToolStreamContentPrefix(rawArgs, toolName)
	if !streamFound {
		return nil
	}
	delta := suffixAfterCommonPrefix(accumulator.LastStreamContent, streamContent)
	if delta == "" {
		return nil
	}
	accumulator.LastStreamContent = streamContent
	return sink(ModelEvent{
		Kind:       ModelEventKindToolCallDelta,
		OccurredAt: time.Now().UTC(),
		Provider:   "anthropic",
		Model:      model,
		ToolCallID: strings.TrimSpace(accumulator.CallID),
		ToolCallDelta: &agentv1.ToolCallDelta{
			Delta: &agentv1.ToolCallDelta_EditToolCallDelta{
				EditToolCallDelta: &agentv1.EditToolCallDelta{
					StreamContentDelta: delta,
				},
			},
		},
	})
}

func isEmptyAnthropicToolInput(input any) bool {
	if input == nil {
		return true
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return false
	}
	switch string(encoded) {
	case "", "null", "{}", "[]":
		return true
	default:
		return false
	}
}

func extractJSONStringFieldPrefix(input string, field string) (string, bool, bool) {
	keyToken := `"` + strings.TrimSpace(field) + `"`
	start := strings.Index(input, keyToken)
	if start < 0 {
		return "", false, false
	}
	index := start + len(keyToken)
	for index < len(input) && isJSONWhitespace(input[index]) {
		index++
	}
	if index >= len(input) || input[index] != ':' {
		return "", false, false
	}
	index++
	for index < len(input) && isJSONWhitespace(input[index]) {
		index++
	}
	if index >= len(input) || input[index] != '"' {
		return "", false, false
	}
	index++

	var builder strings.Builder
	for index < len(input) {
		character := input[index]
		if character == '"' {
			return builder.String(), true, true
		}
		if character != '\\' {
			builder.WriteByte(character)
			index++
			continue
		}
		if index+1 >= len(input) {
			return builder.String(), true, false
		}
		next := input[index+1]
		switch next {
		case '"', '\\', '/':
			builder.WriteByte(next)
			index += 2
		case 'b':
			builder.WriteByte('\b')
			index += 2
		case 'f':
			builder.WriteByte('\f')
			index += 2
		case 'n':
			builder.WriteByte('\n')
			index += 2
		case 'r':
			builder.WriteByte('\r')
			index += 2
		case 't':
			builder.WriteByte('\t')
			index += 2
		case 'u':
			if index+6 > len(input) {
				return builder.String(), true, false
			}
			runeValue, width, ok := decodeUnicodeEscape(input[index:])
			if !ok {
				return builder.String(), true, false
			}
			builder.WriteRune(runeValue)
			index += width
		default:
			builder.WriteByte(next)
			index += 2
		}
	}
	return builder.String(), true, false
}

func decodeUnicodeEscape(input string) (rune, int, bool) {
	if len(input) < 6 || input[0] != '\\' || input[1] != 'u' {
		return 0, 0, false
	}
	value, err := strconv.ParseUint(input[2:6], 16, 16)
	if err != nil {
		return 0, 0, false
	}
	r := rune(value)
	if utf16.IsSurrogate(r) {
		if len(input) < 12 || input[6] != '\\' || input[7] != 'u' {
			return 0, 0, false
		}
		nextValue, nextErr := strconv.ParseUint(input[8:12], 16, 16)
		if nextErr != nil {
			return 0, 0, false
		}
		decoded := utf16.DecodeRune(r, rune(nextValue))
		if decoded == '\uFFFD' {
			return 0, 0, false
		}
		return decoded, 12, true
	}
	return r, 6, true
}

func suffixAfterCommonPrefix(previous string, current string) string {
	if previous == "" {
		return current
	}
	maxPrefix := len(previous)
	if len(current) < maxPrefix {
		maxPrefix = len(current)
	}
	index := 0
	for index < maxPrefix && previous[index] == current[index] {
		index++
	}
	return current[index:]
}

func extractToolStreamContentPrefix(rawArgs string, toolName string) (string, bool) {
	switch strings.TrimSpace(toolName) {
	case "PatchEdit":
		if value, found, _ := extractJSONStringFieldPrefix(rawArgs, "new_string"); found {
			return value, true
		}
	case "Write":
		for _, field := range []string{"contents", "content", "stream_content", "streamContent"} {
			if value, found, _ := extractJSONStringFieldPrefix(rawArgs, field); found {
				return value, true
			}
		}
	}
	return "", false
}

func isJSONWhitespace(character byte) bool {
	switch character {
	case ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}

// anthropicThinkingBudget 计算当前 Anthropic thinking 预算。
func anthropicThinkingBudget(maxTokens int) int {
	if maxTokens <= 0 {
		return 2048
	}
	budget := maxTokens / 2
	if budget < 1024 {
		budget = 1024
	}
	return budget
}
