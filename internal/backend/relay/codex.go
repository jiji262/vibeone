package relay

import (
	"encoding/json"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
)

// writeOpenAIError 按 OpenAI 错误结构返回,Codex CLI 可解析展示 message。
func writeOpenAIError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"type": "api_error", "message": message},
	})
}

func (host *Host) handleCodex(w http.ResponseWriter, r *http.Request) {
	cfg := host.configs.Current()
	rawBody, tooLarge, err := readLimitedBody(r)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "读取请求体失败: "+err.Error())
		return
	}
	if tooLarge {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "请求体超过 64MB 上限")
		return
	}
	var payload map[string]any
	hasJSONBody := len(rawBody) > 0 && json.Unmarshal(rawBody, &payload) == nil && payload != nil
	modelValue := ""
	if hasJSONBody {
		modelValue, _ = payload["model"].(string)
	}
	tier := serverconfig.TierFromAlias(serverconfig.ClientCodex, modelValue)
	provider, target, err := serverconfig.ResolveClientTierTarget(cfg, serverconfig.ClientCodex, tier)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/codex")
	shape := incomingOpenAIShape(rest)
	// V1 仅同形态直转;responses↔chat 转换由 Plan 2 在此分支接入。
	if shape != "" && target.OpenAIEndpoint != "/custom" && target.OpenAIEndpoint != shape {
		writeOpenAIError(w, http.StatusServiceUnavailable,
			"渠道端点形态("+target.OpenAIEndpoint+")与请求("+shape+")不一致,responses↔chat 转换将在后续版本支持")
		return
	}
	outBody := rawBody
	if hasJSONBody && modelValue != "" {
		payload["model"] = target.ModelID
		if shape != "" && target.OpenAIExtraParamsEnabled {
			var extras map[string]any
			if err := json.Unmarshal([]byte(target.OpenAIExtraParamsJSON), &extras); err == nil {
				for key, value := range extras {
					payload[key] = value
				}
			}
		}
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "重写请求体失败: "+encodeErr.Error())
			return
		}
		outBody = encoded
	}
	// 补全类请求按渠道 endpoint 拼接,其余路径原样追加到 BaseURL。
	targetURL := ""
	if shape != "" {
		// 补全类请求:使用 OpenAI 适配器的 endpoint 拼接逻辑
		targetURL = modeladapter.OpenAIEndpointURL(provider.BaseURL, target.OpenAIEndpoint)
	} else {
		// 非补全类路径:原样透传
		targetURL = strings.TrimRight(provider.BaseURL, "/") + rest
	}
	if r.URL.RawQuery != "" {
		targetURL += "?" + r.URL.RawQuery
	}
	host.forward(w, r, targetURL, outBody, provider, writeOpenAIError, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+provider.APIKey)
	})
}

// incomingOpenAIShape 判断请求路径的端点形态;非补全类路径返回空串走透传。
func incomingOpenAIShape(rest string) string {
	trimmed := strings.TrimRight(rest, "/")
	switch {
	case strings.HasSuffix(trimmed, "/responses"):
		return "/v1/responses"
	case strings.HasSuffix(trimmed, "/chat/completions"):
		return "/v1/chat/completions"
	default:
		return ""
	}
}
