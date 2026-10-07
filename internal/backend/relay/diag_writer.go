package relay

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

// summaryRecorder 是摘要的去处:生产为 reqdiag.Default(),测试注入同步捕获。
type summaryRecorder interface {
	Record(summary reqdiag.Summary, secrets ...string)
}

// requestDiag 包装 ResponseWriter,只观察不改写:每次 WriteHeader/Write/Flush/Hijack
// 原样透传,只记录第一次状态码、首字节时间与字节数;请求结束时交出一条摘要。
// 全部方法只在 handler goroutine 上调用,不需要加锁。
type requestDiag struct {
	http.ResponseWriter
	recorder  summaryRecorder
	started   time.Time
	summary   reqdiag.Summary
	status    int
	firstByte time.Time
	hijacked  bool
	class     reqdiag.Class
	origin    reqdiag.Origin
	errorText string
	secrets   []string
}

// beginDiag 在 handler 入口最先调用,使读请求体失败这类早期错误也有摘要;
// 清单外的客户端请求另带 unknownPath 标签(paths.go 的同一判据)。
func (host *Host) beginDiag(writer http.ResponseWriter, request *http.Request, client string) *requestDiag {
	diag := &requestDiag{ResponseWriter: writer, recorder: host.diag, started: time.Now(),
		summary: reqdiag.Summary{Client: client, Route: request.URL.Path,
			UnknownPath: requestRelayPath(request).unknownLabel()}}
	diag.secrets = authHeaderSecrets(request.Header)
	return diag
}

// diagFromWriter 沿 Unwrap 链找回诊断 writer;找不到时返回 nil(方法均 nil 安全)。
func diagFromWriter(writer http.ResponseWriter) *requestDiag {
	for writer != nil {
		if diag, ok := writer.(*requestDiag); ok {
			return diag
		}
		unwrapper, ok := writer.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		writer = unwrapper.Unwrap()
	}
	return nil
}

func (diag *requestDiag) WriteHeader(status int) {
	if diag.status == 0 {
		diag.status = status
	}
	diag.ResponseWriter.WriteHeader(status)
}

func (diag *requestDiag) Write(body []byte) (int, error) {
	if diag.status == 0 {
		diag.status = http.StatusOK
	}
	written, err := diag.ResponseWriter.Write(body)
	if written > 0 && diag.firstByte.IsZero() {
		diag.firstByte = time.Now()
	}
	diag.summary.BytesOut += int64(written)
	return written, err
}

func (diag *requestDiag) Flush() {
	if flusher, ok := diag.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (diag *requestDiag) Unwrap() http.ResponseWriter { return diag.ResponseWriter }

func (diag *requestDiag) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := diag.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("response writer does not support hijacking")
	}
	conn, buffered, err := hijacker.Hijack()
	if err == nil {
		diag.hijacked = true
	}
	return conn, buffered, err
}

// finish 在 handler 返回时调用(defer),汇总并交出摘要。
func (diag *requestDiag) finish() {
	if diag == nil || diag.recorder == nil {
		return
	}
	summary := diag.summary
	summary.At = diag.started.UTC()
	summary.TotalMs = time.Since(diag.started).Milliseconds()
	summary.Status = diag.status
	if diag.hijacked && summary.Status == 0 {
		summary.Status = http.StatusSwitchingProtocols
	}
	if !diag.firstByte.IsZero() {
		summary.TTFBMs = diag.firstByte.Sub(diag.started).Milliseconds()
	}
	summary.Stream = isEventStream(diag.Header().Get("Content-Type"))
	summary.Class, summary.Origin = diag.outcome()
	summary.Error = diag.errorText
	diag.recorder.Record(summary, diag.secrets...)
}

// outcome 优先采用调用点已知的分类(自造错误、流中途失败),其次按状态码归类。
func (diag *requestDiag) outcome() (reqdiag.Class, reqdiag.Origin) {
	switch {
	case diag.class != "":
		return diag.class, diag.origin
	case diag.hijacked:
		return reqdiag.ClassOK, ""
	case diag.status == 0:
		return reqdiag.ClassUnknown, reqdiag.OriginVibeOne
	}
	class := reqdiag.ClassifyHTTPStatus(diag.status)
	return class, reqdiag.DefaultOrigin(class)
}

// noteRoute 记录解析出的档位、Provider 与目标模型;Provider 的 apiKey 加入脱敏名单。
func (diag *requestDiag) noteRoute(tier string, provider serverconfig.ProviderConfig, model string) {
	if diag == nil {
		return
	}
	diag.summary.Tier, diag.summary.ProviderID, diag.summary.Model = tier, provider.ID, model
	diag.secrets = append(diag.secrets, provider.APIKey)
}

// noteUpstream 记录上游 host,并把实际发出的凭据与自定义头取值加入脱敏名单。
func (diag *requestDiag) noteUpstream(upstreamURL string, header http.Header, provider serverconfig.ProviderConfig) {
	if diag == nil {
		return
	}
	if parsed, err := url.Parse(upstreamURL); err == nil {
		diag.summary.UpstreamHost = parsed.Host
	}
	diag.secrets = append(diag.secrets, authHeaderSecrets(header)...)
	diag.secrets = append(diag.secrets, customHeaderValues(provider)...)
}

// noteSelfError 由 writeSelfError 调用:来源是 VibeOne(客户端取消记为 client)。
func (diag *requestDiag) noteSelfError(failure selfError) {
	if diag == nil {
		return
	}
	diag.class, diag.origin = failure.class, reqdiag.OriginVibeOne
	if failure.class == reqdiag.ClassClientCancelled {
		diag.origin = reqdiag.OriginClient
	}
	diag.errorText = failure.detail
}

// noteUpstreamError 记录上游错误原话(分类仍按状态码);写回给客户端的字节不受影响。
func (diag *requestDiag) noteUpstreamError(message string) {
	if diag != nil {
		diag.errorText = message
	}
}

// noteRequestID 记录与用量捕获同源的请求 ID。
func (diag *requestDiag) noteRequestID(requestID string) {
	if diag != nil {
		diag.summary.RequestID = requestID
	}
}

// noteStream 记录已开流之后的终态。正常结束不改变按状态码的归类;
// 上游本就回了错误状态时,错误体读一半断开仍按状态码归类。
// 上游流内报错记 upstream_error,只有真正写回客户端失败才记 client_cancelled。
func (diag *requestDiag) noteStream(outcome streamOutcome, reqCtxErr error) {
	if diag == nil || diag.status >= http.StatusBadRequest {
		return
	}
	switch {
	case outcome.upstreamErr != nil:
		diag.class, diag.errorText = reqdiag.ClassUpstreamError, outcome.upstreamErr.Error()
	case outcome.writeErr != nil:
		diag.class, diag.errorText = reqdiag.ClassClientCancelled, "写回客户端失败: "+outcome.writeErr.Error()
	case outcome.readErr != nil:
		diag.class = reqdiag.ClassifyStreamRead(outcome.idle, reqCtxErr)
		diag.errorText = "读取上游响应中断: " + outcome.readErr.Error()
	default:
		return
	}
	diag.origin = reqdiag.DefaultOrigin(diag.class)
}

// noteStreamDisposition 在流中途失败的错误文本后追加处置方式(如中断了客户端连接)。
func (diag *requestDiag) noteStreamDisposition(disposition string) {
	if diag == nil {
		return
	}
	if diag.errorText != "" {
		diag.errorText += "；"
	}
	diag.errorText += disposition
}

// authHeaderSecrets 取出鉴权头的完整取值与去掉 scheme 后的令牌部分。
func authHeaderSecrets(header http.Header) []string {
	var secrets []string
	for _, key := range strippedAuthHeaders {
		for _, value := range header.Values(key) {
			secrets = append(secrets, value)
			if fields := strings.Fields(value); len(fields) > 1 {
				secrets = append(secrets, fields[len(fields)-1])
			}
		}
	}
	return secrets
}

func customHeaderValues(provider serverconfig.ProviderConfig) []string {
	if !provider.CustomHeadersEnabled {
		return nil
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(provider.CustomHeadersJSON), &headers); err != nil {
		return nil
	}
	values := make([]string, 0, len(headers))
	for _, value := range headers {
		values = append(values, value)
	}
	return values
}
