package relay

import (
	"encoding/json"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

type codexUpstreamRoute struct {
	baseURL, endpoint, rest, rawQuery, shape string
}

type codexBodyRewrite struct {
	payload    map[string]any
	rawBody    []byte
	modelValue string
	target     serverconfig.ProviderModelConfig
	shape      string
}

func (host *Host) handleCodex(w http.ResponseWriter, r *http.Request) {
	host.markClientRequest(serverconfig.ClientCodex)
	diag := host.beginDiag(w, r, serverconfig.ClientCodex)
	defer diag.finish()
	w = diag
	if isWebSocketUpgrade(r) {
		capture := host.beginUsage(w, r, nil)
		defer capture.Finish()
		host.handleCodexWebSocket(capture.writer, capture.request)
		return
	}
	rawBody, tooLarge, err := readLimitedBody(r)
	if err != nil {
		writeSelfError(w, openAIErrorShape, selfError{class: reqdiag.ClassRequestInvalid,
			status: http.StatusBadRequest, detail: "读取请求体失败: " + err.Error()})
		return
	}
	if tooLarge {
		writeSelfError(w, openAIErrorShape, selfError{class: reqdiag.ClassBodyTooLarge,
			status: http.StatusRequestEntityTooLarge, detail: "请求体超过 64MB 上限"})
		return
	}
	capture := host.beginUsage(w, r, rawBody)
	w, r = capture.writer, capture.request
	defer capture.Finish()
	host.forwardCodexRequest(w, r, rawBody)
}

func (host *Host) forwardCodexRequest(w http.ResponseWriter, r *http.Request, rawBody []byte) {
	var payload map[string]any
	hasJSONBody := len(rawBody) > 0 && json.Unmarshal(rawBody, &payload) == nil && payload != nil
	modelValue := ""
	if hasJSONBody {
		modelValue, _ = payload["model"].(string)
	}
	tier := serverconfig.TierFromAlias(serverconfig.ClientCodex, modelValue)
	provider, target, err := serverconfig.ResolveClientTierTarget(host.configs.Current(), serverconfig.ClientCodex, tier)
	if err != nil {
		writeSelfError(w, openAIErrorShape, selfError{class: reqdiag.ClassRouteMissing,
			status: http.StatusServiceUnavailable, detail: err.Error()})
		return
	}
	diagFromWriter(w).noteRoute(tier, provider, target.ModelID)
	rest := strings.TrimPrefix(r.URL.Path, "/codex")
	shape := incomingOpenAIShape(rest)
	if provider.CredentialSource == serverconfig.CredentialSourceLocalCodex {
		host.forwardLocalCodex(localCodexForwardRequest{writer: w, request: r, provider: provider, target: target,
			payload: payload, hasJSONBody: hasJSONBody, rawBody: rawBody, shape: shape})
		return
	}
	if shape == "/v1/chat/completions" && target.OpenAIEndpoint == "/v1/responses" {
		writeSelfError(w, openAIErrorShape, selfError{class: reqdiag.ClassRequestRejected, status: http.StatusServiceUnavailable,
			detail: "渠道端点形态(/v1/responses)与请求(/v1/chat/completions)不一致,chat→responses 反向转换暂不支持"})
		return
	}
	if shape == "/v1/responses" && target.OpenAIEndpoint == "/v1/chat/completions" {
		if !hasJSONBody {
			writeSelfError(w, openAIErrorShape, selfError{class: reqdiag.ClassConvertFailed,
				status: http.StatusBadRequest, detail: "responses→chat 转换要求请求体为 JSON"})
			return
		}
		host.forwardCodexConverted(codexConversionRequest{writer: w, request: r, provider: provider, target: target, payload: payload})
		return
	}
	outBody, err := rewriteCodexBody(codexBodyRewrite{payload: payload, rawBody: rawBody,
		modelValue: modelValue, target: target, shape: shape})
	if err != nil {
		writeSelfError(w, openAIErrorShape, selfError{class: reqdiag.ClassInternal,
			status: http.StatusInternalServerError, detail: "重写请求体失败: " + err.Error()})
		return
	}
	host.forward(forwardRequest{
		writer: w, request: r, upstreamURL: codexUpstreamURL(codexUpstreamRoute{
			baseURL: provider.BaseURL, endpoint: target.OpenAIEndpoint, rest: rest, rawQuery: r.URL.RawQuery, shape: shape}),
		body: outBody, provider: provider, errorShape: openAIErrorShape, streamFailure: openAIFailureShape(shape),
		applyAuth: func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+provider.APIKey) },
	})
}

func rewriteCodexBody(options codexBodyRewrite) ([]byte, error) {
	if options.payload == nil || options.modelValue == "" {
		return options.rawBody, nil
	}
	options.payload["model"] = options.target.ModelID
	applyOpenAIExtraParams(options.payload, options.shape, options.target)
	return json.Marshal(options.payload)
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
func codexUpstreamURL(route codexUpstreamRoute) string {
	target := ""
	if route.shape != "" {
		// 补全类请求:使用 OpenAI 适配器的 endpoint 拼接逻辑
		target = modeladapter.OpenAIEndpointURL(route.baseURL, route.endpoint)
	} else {
		// 非补全类路径:原样透传
		target = strings.TrimRight(route.baseURL, "/") + route.rest
	}
	if route.rawQuery != "" {
		target += "?" + route.rawQuery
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
