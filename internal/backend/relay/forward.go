package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

// maxRelayBodyBytes 与 MITM 侧保持同级别的 64MB 请求体上限。
const maxRelayBodyBytes = 64 << 20

type forwardRequest struct {
	writer      http.ResponseWriter
	request     *http.Request
	upstreamURL string
	body        []byte
	provider    serverconfig.ProviderConfig
	errorShape  errorShape
	applyAuth   func(*http.Request)
	// streamFailure 是中途失败时可补的终止错误帧形态;零值(非补全路径)只能中断连接。
	streamFailure streamFailureShape
}

// hopByHopHeaders 逐跳头不转发;strippedAuthHeaders 剥离客户端占位鉴权。
var hopByHopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

var strippedAuthHeaders = []string{"Authorization", "X-Api-Key", "Api-Key"}

// cookieHeader 不转发:CLI 客户端不带 Cookie,带了的只可能来自浏览器上下文,
// 不能经中继随真实凭据一起送到上游(直通与 WebSocket 同一规则)。
const cookieHeader = "Cookie"

func readLimitedBody(r *http.Request) ([]byte, bool, error) {
	if r.Body == nil {
		return nil, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxRelayBodyBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxRelayBodyBytes {
		return nil, true, nil
	}
	return data, false, nil
}

func copyForwardHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	for _, key := range hopByHopHeaders {
		dst.Del(key)
	}
	for _, key := range strippedAuthHeaders {
		dst.Del(key)
	}
	dst.Del(cookieHeader)
	dst.Del("Host")
	dst.Del("Content-Length")
}

func copyResponseHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	for _, key := range hopByHopHeaders {
		dst.Del(key)
	}
}

// applyCustomHeaders 应用 Provider 级自定义请求头,最后执行以便覆盖默认值。
func applyCustomHeaders(req *http.Request, provider serverconfig.ProviderConfig) {
	if !provider.CustomHeadersEnabled {
		return
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(provider.CustomHeadersJSON), &headers); err != nil {
		return
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
}

// forward 发起上游请求并流式回写:每读一块立即 Flush,SSE 零缓冲;
// 空闲兜底复用 providerStreamIdleTimeout,长时间无字节到达时切断上游连接。
func (host *Host) forward(options forwardRequest) {
	// 即将真正转发给上游,登记渠道活跃度(见 agent/model/activity.go 键选型说明)。
	modeladapter.MarkProviderActivity(options.provider.CredentialSource)
	idleCtx, watchdog := modeladapter.NewProviderStreamIdleWatchdog(options.request.Context(), host.idleTimeout(options.request.Context()))
	defer watchdog.Stop()
	upstreamReq, err := http.NewRequestWithContext(idleCtx, options.request.Method, options.upstreamURL, bytes.NewReader(options.body))
	if err != nil {
		writeSelfError(options.writer, options.errorShape, selfError{class: reqdiag.ClassInternal,
			status: http.StatusInternalServerError, detail: "构造上游请求失败: " + err.Error()})
		return
	}
	copyForwardHeaders(upstreamReq.Header, options.request.Header)
	options.applyAuth(upstreamReq)
	applyCustomHeaders(upstreamReq, options.provider)
	diagFromWriter(options.writer).noteUpstream(options.upstreamURL, upstreamReq.Header, options.provider)
	identity := identityFromContext(options.request.Context())
	host.observeAuthenticatedRequest(upstreamReq, options.body, identity)
	response, err := host.upstream.Do(upstreamReq)
	if err != nil {
		writeSelfError(options.writer, options.errorShape, upstreamRequestFailure(err, watchdog, options.request))
		return
	}
	response.Body = captureUpstreamBody(response, host.usageObserver.Load(), identity)
	watchdog.AttachBody(response.Body)
	defer response.Body.Close()
	if options.provider.CredentialSource == serverconfig.CredentialSourceLocalCodex {
		switch response.StatusCode {
		case http.StatusUnauthorized:
			// 401 判定必须早于 WriteHeader:响应头一旦发出便不可改写(设计 spec §4.6)。
			interceptLocalCodexUnauthorized(options.writer, response)
			return
		case http.StatusTooManyRequests, http.StatusBadRequest:
			// 429/400 复用与直连路径相同的 annotate 逻辑(C2 对等性要求),
			// 同样必须早于 WriteHeader 判定。
			interceptLocalCodexAnnotatedError(options.writer, response, options.errorShape)
			return
		}
	}
	copyResponseHeaders(options.writer.Header(), response.Header)
	options.writer.WriteHeader(response.StatusCode)
	writer, tail := host.trackFrameTail(options)
	writer, terminal := trackTerminalEvent(writer, options)
	outcome := streamCopy(writer, response.Body, watchdog)
	finishDirectStream(options, directStreamEnd{status: response.StatusCode, outcome: outcome, tail: tail, terminal: terminal})
}

// streamOutcome 是直通流的终态:readErr 不含正常结束的 io.EOF;
// upstreamErr 是上游在流内报的错(只有转换路径能识别),writeErr 只表示写回客户端失败;
// idle 表示终止时空闲看门狗已触发。是否补错误事件或中断连接由调用方决定。
type streamOutcome struct {
	readErr     error
	writeErr    error
	upstreamErr error
	idle        bool
}

// streamCopy 纯字节直通;每转发一块即视为有效内容,重置空闲计时。
func streamCopy(w http.ResponseWriter, body io.Reader, watchdog *modeladapter.ProviderStreamIdleWatchdog) streamOutcome {
	flusher, _ := w.(http.Flusher)
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := body.Read(buffer)
		if n > 0 {
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return streamOutcome{writeErr: writeErr, idle: watchdog.Err() != nil}
			}
			watchdog.MarkEffectiveContent()
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr == io.EOF {
			return streamOutcome{}
		}
		if readErr != nil {
			return streamOutcome{readErr: readErr, idle: watchdog.Err() != nil}
		}
	}
}
