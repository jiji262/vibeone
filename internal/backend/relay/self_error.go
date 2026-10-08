// self_error.go 是 relay 写回错误响应的唯一出口:
//   - VibeOne 自己产生的错误走 writeSelfError:message 加「VibeOne：」前缀并写明分类,
//     附 X-VibeOne-Error-Origin / X-VibeOne-Error-Class 两个头;HTTP 状态码与
//     error.type 保持不变,不改变客户端的解析与重试判定。
//   - 经中文注释的上游错误(本机 Codex 429/400)走 writeAnnotatedUpstreamError:
//     来源是上游,不加任何 VibeOne 标记,字节与改造前一致。
//
// 底层 writeAnthropicError / writeOpenAIError / writeShapedError 只允许本文件引用,
// 由 self_error_static_test.go 守护。分类闭集只在 internal/reqdiag 定义。
package relay

import (
	"encoding/json"
	"net/http"

	modeladapter "cursor/internal/backend/agent/model"
	"cursor/internal/reqdiag"
)

const (
	errorOriginHeader = "X-VibeOne-Error-Origin"
	errorClassHeader  = "X-VibeOne-Error-Class"
	selfErrorPrefix   = "VibeOne："
	// unknownSelfErrorSummary 用于闭集里没有专门人话的分类(如 unknown)。
	unknownSelfErrorSummary = "请求未完成"
)

// errorShape 是客户端期望的错误体结构。
type errorShape int

const (
	anthropicErrorShape errorShape = iota + 1
	openAIErrorShape
)

// selfError 是一条 VibeOne 自造错误;detail 是改造前的原 message,原样保留。
type selfError struct {
	class  reqdiag.Class
	status int
	detail string
	cause  reqdiag.ConnectCause
}

// errorReply 是一条不加标记、原样写回的错误。
type errorReply struct {
	status  int
	message string
}

var selfErrorSummaries = map[reqdiag.Class]string{
	reqdiag.ClassRouteMissing:      "未接管或渠道不可用",
	reqdiag.ClassRequestRejected:   "本机中继不支持这个请求",
	reqdiag.ClassRequestInvalid:    "请求无效",
	reqdiag.ClassBodyTooLarge:      "请求体过大",
	reqdiag.ClassConvertFailed:     "协议转换失败",
	reqdiag.ClassAuthInvalid:       "本机凭据不可用",
	reqdiag.ClassConnectFailed:     "连不上上游",
	reqdiag.ClassIdleTimeout:       "上游长时间没有响应",
	reqdiag.ClassStreamInterrupted: "上游响应中途断开",
	reqdiag.ClassClientCancelled:   "客户端已取消请求",
	reqdiag.ClassInternal:          "内部错误",
}

var connectCauseHints = map[reqdiag.ConnectCause]string{
	reqdiag.ConnectCauseProxy:   "网络代理连接失败",
	reqdiag.ConnectCauseDNS:     "域名解析失败",
	reqdiag.ConnectCauseRefused: "对方拒绝连接",
	reqdiag.ConnectCauseTLS:     "TLS 握手失败",
	reqdiag.ConnectCauseTimeout: "连接超时",
}

// writeSelfError 写回 VibeOne 自造错误:来源头 + 分类头 + 带前缀的 message。
func writeSelfError(w http.ResponseWriter, shape errorShape, failure selfError) {
	diagFromWriter(w).noteSelfError(failure)
	w.Header().Set(errorOriginHeader, string(reqdiag.OriginVibeOne))
	w.Header().Set(errorClassHeader, string(failure.class))
	writeShapedError(w, shape, errorReply{status: failure.status, message: selfErrorMessage(failure)})
}

// writeAnnotatedUpstreamError 写回经中文注释的上游错误,不加任何 VibeOne 标记。
func writeAnnotatedUpstreamError(w http.ResponseWriter, shape errorShape, reply errorReply) {
	diagFromWriter(w).noteUpstreamError(reply.message)
	writeShapedError(w, shape, reply)
}

func writeShapedError(w http.ResponseWriter, shape errorShape, reply errorReply) {
	if shape == anthropicErrorShape {
		writeAnthropicError(w, reply.status, reply.message)
		return
	}
	writeOpenAIError(w, reply.status, reply.message)
}

// selfErrorMessage 拼出「VibeOne：<分类人话>[，<连接成因>]（<原 message>）」。
func selfErrorMessage(failure selfError) string {
	summary := selfErrorSummaries[failure.class]
	if summary == "" {
		summary = unknownSelfErrorSummary
	}
	if hint := connectCauseHints[failure.cause]; hint != "" {
		summary += "，" + hint
	}
	if failure.detail == "" {
		return selfErrorPrefix + summary
	}
	return selfErrorPrefix + summary + "（" + failure.detail + "）"
}

// upstreamRequestFailure 归类拿到上游响应头之前的失败,状态码恒为 502。
// 看门狗超时同样表现为 ctx 取消,所以先查 watchdog.Err()(watchdog 可为 nil)。
func upstreamRequestFailure(err error, watchdog *modeladapter.ProviderStreamIdleWatchdog, request *http.Request) selfError {
	idleErr := watchdog.Err()
	if idleErr != nil {
		err = idleErr
	}
	class := reqdiag.ClassifyTransport(err, idleErr != nil, request.Context().Err())
	failure := selfError{class: class, status: http.StatusBadGateway, detail: "请求上游失败: " + err.Error()}
	if class == reqdiag.ClassConnectFailed {
		failure.cause = reqdiag.ConnectCauseOf(err)
	}
	return failure
}

// writeAnthropicError 按 Anthropic 错误结构返回,Claude Code 可解析展示 message。
func writeAnthropicError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":  "error",
		"error": map[string]any{"type": "api_error", "message": message},
	})
}

// writeOpenAIError 按 OpenAI 错误结构返回,Codex CLI 可解析展示 message。
func writeOpenAIError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"type": "api_error", "message": message},
	})
}
