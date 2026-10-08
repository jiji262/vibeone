package relay

import (
	"encoding/json"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

func (host *Host) handleClaude(w http.ResponseWriter, r *http.Request) {
	host.markClientRequest(serverconfig.ClientClaudeCode)
	host.pathLog.observe(requestRelayPath(r))
	diag := host.beginDiag(w, r, serverconfig.ClientClaudeCode)
	defer diag.finish()
	w = diag
	if isWebSocketUpgrade(r) {
		capture := host.beginUsage(w, r, nil)
		defer capture.Finish()
		host.handleClaudeWebSocket(capture.writer, capture.request)
		return
	}
	rawBody, tooLarge, err := readLimitedBody(r)
	if err != nil {
		writeSelfError(w, anthropicErrorShape, selfError{class: reqdiag.ClassRequestInvalid,
			status: http.StatusBadRequest, detail: "读取请求体失败: " + err.Error()})
		return
	}
	if tooLarge {
		writeSelfError(w, anthropicErrorShape, selfError{class: reqdiag.ClassBodyTooLarge,
			status: http.StatusRequestEntityTooLarge, detail: "请求体超过 64MB 上限"})
		return
	}
	capture := host.beginUsage(w, r, rawBody)
	w, r = capture.writer, capture.request
	defer capture.Finish()
	host.forwardClaudeRequest(w, r, rawBody)
}

func (host *Host) forwardClaudeRequest(w http.ResponseWriter, r *http.Request, rawBody []byte) {
	var payload map[string]any
	hasJSONBody := len(rawBody) > 0 && json.Unmarshal(rawBody, &payload) == nil && payload != nil
	modelValue := ""
	if hasJSONBody {
		modelValue, _ = payload["model"].(string)
	}
	tier := serverconfig.TierFromAlias(serverconfig.ClientClaudeCode, modelValue)
	provider, target, err := serverconfig.ResolveClientTierTarget(host.configs.Current(), serverconfig.ClientClaudeCode, tier)
	if err != nil {
		writeSelfError(w, anthropicErrorShape, selfError{class: reqdiag.ClassRouteMissing,
			status: http.StatusServiceUnavailable, detail: err.Error()})
		return
	}
	diagFromWriter(w).noteRoute(tier, provider, target.ModelID)
	path := requestRelayPath(r)
	outBody := rawBody
	if hasJSONBody && modelValue != "" {
		payload["model"] = target.ModelID
		if path.anthropicTuning {
			applyAnthropicTuning(payload, target)
		}
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			writeSelfError(w, anthropicErrorShape, selfError{class: reqdiag.ClassInternal,
				status: http.StatusInternalServerError, detail: "重写请求体失败: " + encodeErr.Error()})
			return
		}
		outBody = encoded
	}
	host.forward(forwardRequest{
		writer: w, request: r, upstreamURL: claudeUpstreamURL(provider.BaseURL, path.rest, r.URL.RawQuery),
		body: outBody, provider: provider, errorShape: anthropicErrorShape, streamFailure: path.failureShape(),
		applyAuth: func(req *http.Request) {
			modeladapter.ApplyAnthropicCompatibleAuthHeaders(req, provider.APIKey)
			if strings.TrimSpace(req.Header.Get("anthropic-version")) == "" {
				req.Header.Set("anthropic-version", "2023-06-01")
			}
		},
	})
}

// applyAnthropicTuning 应用渠道级调参:extra params 覆盖同名字段,
// AnthropicMaxTokens 作为 max_tokens 上限收紧(与 Cursor 路径语义一致)。
func applyAnthropicTuning(payload map[string]any, target serverconfig.ProviderModelConfig) {
	if target.AnthropicExtraParamsEnabled {
		var extras map[string]any
		if err := json.Unmarshal([]byte(target.AnthropicExtraParamsJSON), &extras); err == nil {
			for key, value := range extras {
				payload[key] = value
			}
		}
	}
	if target.AnthropicMaxTokens > 0 {
		limit := float64(target.AnthropicMaxTokens)
		current, ok := payload["max_tokens"].(float64)
		if !ok || current > limit {
			payload["max_tokens"] = target.AnthropicMaxTokens
		}
	}
}

// claudeUpstreamURL 拼接上游地址:/v1/messages 走与 Cursor 路径相同的端点规则,
// 其余子路径(count_tokens 等)在 messages 端点基础上追加;其他路径透传,
// base 已带版本段时不重复拼 /v1(版本判定与 messages 端点同源)。
func claudeUpstreamURL(baseURL string, rest string, rawQuery string) string {
	messagesURL := modeladapter.AnthropicEndpointURL(baseURL)
	target := ""
	switch {
	case rest == "/v1/messages" || rest == "/v1/messages/":
		target = messagesURL
	case strings.HasPrefix(rest, "/v1/messages/"):
		target = messagesURL + strings.TrimPrefix(rest, "/v1/messages")
	default:
		target = modeladapter.AnthropicPassthroughURL(baseURL, rest)
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
}
