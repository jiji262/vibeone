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
	host.markClientRequest(serverconfig.ClientCodex)
	cfg := host.configs.Current()
	rawBody, tooLarge, err := readLimitedBody(r)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "读取请求体失败: "+err.Error())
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
	if provider.CredentialSource == serverconfig.CredentialSourceLocalCodex {
		host.forwardLocalCodex(w, r, provider, target, payload, hasJSONBody, rawBody, shape)
		return
	}
	if shape == "/v1/chat/completions" && target.OpenAIEndpoint == "/v1/responses" {
		// 反向(chat 客户端→responses 渠道)V1 不做:Codex 客户端 wire_api
		// 固定为 responses(spec §4.1),chat 入口无真实流量,成本留给 V2。
		writeOpenAIError(w, http.StatusServiceUnavailable,
			"渠道端点形态(/v1/responses)与请求(/v1/chat/completions)不一致,chat→responses 反向转换暂不支持")
		return
	}
	if shape == "/v1/responses" && target.OpenAIEndpoint == "/v1/chat/completions" {
		if !hasJSONBody {
			writeOpenAIError(w, http.StatusBadRequest, "responses→chat 转换要求请求体为 JSON")
			return
		}
		host.forwardCodexConverted(w, r, provider, target, payload)
		return
	}
	outBody := rawBody
	if hasJSONBody && modelValue != "" {
		payload["model"] = target.ModelID
		applyOpenAIExtraParams(payload, shape, target)
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "重写请求体失败: "+encodeErr.Error())
			return
		}
		outBody = encoded
	}
	host.forward(w, r, codexUpstreamURL(provider.BaseURL, target.OpenAIEndpoint, rest, r.URL.RawQuery, shape), outBody, provider, writeOpenAIError, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+provider.APIKey)
	})
}

// applyOpenAIExtraParams 应用渠道级调参:对于补全类请求,将 extra params 注入 payload。
func applyOpenAIExtraParams(payload map[string]any, shape string, target serverconfig.ProviderModelConfig) {
	if shape != "" && target.OpenAIExtraParamsEnabled {
		var extras map[string]any
		if err := json.Unmarshal([]byte(target.OpenAIExtraParamsJSON), &extras); err == nil {
			for key, value := range extras {
				payload[key] = value
			}
		}
	}
}

// codexUpstreamURL 拼接上游地址:补全类请求按 endpoint 拼接,其余路径原样追加到 BaseURL。
func codexUpstreamURL(baseURL string, endpoint string, rest string, rawQuery string, shape string) string {
	target := ""
	if shape != "" {
		// 补全类请求:使用 OpenAI 适配器的 endpoint 拼接逻辑
		target = modeladapter.OpenAIEndpointURL(baseURL, endpoint)
	} else {
		// 非补全类路径:原样透传
		target = strings.TrimRight(baseURL, "/") + rest
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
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
