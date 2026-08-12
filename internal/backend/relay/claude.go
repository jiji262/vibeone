package relay

import (
	"encoding/json"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
)

// writeAnthropicError 按 Anthropic 错误结构返回,Claude Code 可解析展示 message。
func writeAnthropicError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":  "error",
		"error": map[string]any{"type": "api_error", "message": message},
	})
}

func (host *Host) handleClaude(w http.ResponseWriter, r *http.Request) {
	host.markClientRequest(serverconfig.ClientClaudeCode)
	if isWebSocketUpgrade(r) {
		capture := host.beginUsage(w, r, nil)
		defer capture.Finish()
		host.handleClaudeWebSocket(capture.writer, capture.request)
		return
	}
	rawBody, tooLarge, err := readLimitedBody(r)
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "读取请求体失败: "+err.Error())
		return
	}
	if tooLarge {
		writeAnthropicError(w, http.StatusRequestEntityTooLarge, "请求体超过 64MB 上限")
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
		writeAnthropicError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/claude")
	outBody := rawBody
	if hasJSONBody && modelValue != "" {
		payload["model"] = target.ModelID
		if strings.HasSuffix(rest, "/v1/messages") || rest == "/v1/messages" {
			applyAnthropicTuning(payload, target)
		}
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			writeAnthropicError(w, http.StatusInternalServerError, "重写请求体失败: "+encodeErr.Error())
			return
		}
		outBody = encoded
	}
	host.forward(forwardRequest{
		writer: w, request: r, upstreamURL: claudeUpstreamURL(provider.BaseURL, rest, r.URL.RawQuery),
		body: outBody, provider: provider, writeError: writeAnthropicError,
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
// 其余子路径(count_tokens 等)在 messages 端点基础上追加。
func claudeUpstreamURL(baseURL string, rest string, rawQuery string) string {
	messagesURL := modeladapter.AnthropicEndpointURL(baseURL)
	target := ""
	switch {
	case rest == "/v1/messages" || rest == "/v1/messages/":
		target = messagesURL
	case strings.HasPrefix(rest, "/v1/messages/"):
		target = messagesURL + strings.TrimPrefix(rest, "/v1/messages")
	default:
		target = strings.TrimRight(baseURL, "/") + rest
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
}
