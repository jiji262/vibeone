// local_codex.go 是本机 Codex 账号渠道在 relay 路径上的适配:
// 凭据运行时注入、请求体白名单裁剪、固定私有端点覆写、401 失效标记。
// 整形规则本体在 modeladapter(local_codex.go),此处只做接线。
package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
	"cursor/internal/reqdiag"
)

// maxLocalCodexErrorBodyBytes 是 401 拦截时错误体读取上限,私有端点错误体极小。
const maxLocalCodexErrorBodyBytes = 64 * 1024

type localCodexForwardRequest struct {
	writer      http.ResponseWriter
	request     *http.Request
	provider    serverconfig.ProviderConfig
	target      serverconfig.ProviderModelConfig
	payload     map[string]any
	hasJSONBody bool
	rawBody     []byte
	shape       string
}

// localCodexAPIRootOverride 仅供测试注入假上游;生产恒为空,使用固定私有端点。
var localCodexAPIRootOverride = ""

func localCodexAPIRoot() string {
	if localCodexAPIRootOverride != "" {
		return localCodexAPIRootOverride
	}
	return strings.TrimSuffix(modeladapter.LocalCodexResponsesURL, "/responses")
}

// localCodexRelayURL 计算上游地址:补全类请求恒用固定私有端点(绕过通用端点
// 推导,其兜底规则会拼出 /v1 前缀,实测 404),其余路径原样追加到私有 API 根。
func localCodexRelayURL(requestPath string, rawQuery string, shape string) string {
	target := localCodexAPIRoot() + "/responses"
	if shape == "" {
		target = localCodexAPIRoot() + strings.TrimPrefix(requestPath, "/codex")
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
}

// forwardLocalCodex 处理本机 Codex 账号渠道的转发。chat/completions 形态明确
// 拒绝(私有端点仅 responses 形态,且不进入协议转换分支)。
func (host *Host) forwardLocalCodex(options localCodexForwardRequest) {
	if options.shape == "/v1/chat/completions" {
		writeSelfError(options.writer, openAIErrorShape, selfError{class: reqdiag.ClassRequestRejected,
			status: http.StatusServiceUnavailable, detail: "本机 Codex 账号渠道仅支持 responses 形态请求"})
		return
	}
	if strings.TrimSpace(codexauth.Token()) == "" {
		writeSelfError(options.writer, openAIErrorShape, localCodexLoginMissing())
		return
	}
	outBody := options.rawBody
	if options.hasJSONBody && options.shape != "" {
		options.payload["model"] = options.target.ModelID
		applyOpenAIExtraParams(options.payload, options.shape, options.target)
		modeladapter.SanitizeCodexResponsesBody(options.payload)
		encoded, encodeErr := json.Marshal(options.payload)
		if encodeErr != nil {
			writeSelfError(options.writer, openAIErrorShape, selfError{class: reqdiag.ClassInternal,
				status: http.StatusInternalServerError, detail: "重写请求体失败: " + encodeErr.Error()})
			return
		}
		outBody = encoded
	}
	release, slotErr := modeladapter.AcquireLocalCodexSlot(options.request.Context())
	if slotErr != nil {
		writeSelfError(options.writer, openAIErrorShape, selfError{status: http.StatusServiceUnavailable, detail: slotErr.Error(),
			class: reqdiag.ClassifyTransport(slotErr, false, options.request.Context().Err())})
		return
	}
	defer release()
	host.forward(forwardRequest{
		writer: options.writer, request: options.request,
		upstreamURL: localCodexRelayURL(options.request.URL.Path, options.request.URL.RawQuery, options.shape),
		body:        outBody, provider: options.provider, errorShape: openAIErrorShape,
		streamFailure: openAIFailureShape(options.shape),
		applyAuth:     func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+codexauth.Token()) },
	})
}

// interceptLocalCodexUnauthorized 在 WriteHeader 之前拦截 401:命中
// token_invalidated 时标记本机凭据失效(不重试、不刷新,设计 spec §3.3),
// 随后把原始错误体透传给客户端。
func interceptLocalCodexUnauthorized(w http.ResponseWriter, response *http.Response) {
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxLocalCodexErrorBodyBytes))
	if bytes.Contains(bytes.ToLower(body), []byte("token_invalidated")) {
		codexauth.MarkInvalid()
	}
	copyResponseHeaders(w.Header(), response.Header)
	// 错误体已整体读入,长度可能与上游 Content-Length 不一致,删掉让 net/http 重算。
	w.Header().Del("Content-Length")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write(body)
}

// interceptLocalCodexAnnotatedError 在 WriteHeader 之前拦截 429/400:把上游原始
// 响应体交给 modeladapter 统一的 annotate 逻辑(与直连路径共用),把裸错误改写
// 为中文提示后按客户端期望的错误结构写回,原状态码不变(C2 对等性要求)。
// 来源是上游,不加 VibeOne 标记。
func interceptLocalCodexAnnotatedError(w http.ResponseWriter, response *http.Response, shape errorShape) {
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxLocalCodexErrorBodyBytes))
	annotated := modeladapter.BuildLocalCodexUpstreamError(response.StatusCode, body)
	writeAnnotatedUpstreamError(w, shape, errorReply{status: response.StatusCode, message: annotated.Error()})
}

// localCodexLoginMissing 是本机 Codex 登录态缺失时的自造错误(relay 与 WebSocket 共用)。
func localCodexLoginMissing() selfError {
	return selfError{class: reqdiag.ClassAuthInvalid, status: http.StatusServiceUnavailable,
		detail: "本机 Codex 登录态不可用，请先运行 codex login"}
}
