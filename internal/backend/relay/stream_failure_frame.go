// stream_failure_frame.go 是直通流中途失败时按客户端协议补一帧终止错误事件的实现,
// 默认关闭(保守模式只中断连接)。补帧只在四条同时满足时发生,任一不满足仍中断连接:
// 事件流、无压缩编码、已写字节停在 SSE 帧边界、补帧开启且是补全路径。
package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"cursor/internal/reqdiag"
)

// streamFailureFramesEnabled 决定上游中途失败时能否补终止错误帧。保守模式为 false:一律中断连接。
// 放开条件:真机确认 Claude Code 收到 event: error(api_error)、Codex 收到
// response.failed(server_error)后,仍按今天断流的语义自动重试(补帧可能让客户端直接
// 结束本轮,把原来能自动恢复的断流变成可见失败),并把真机结果写进提交说明。
const streamFailureFramesEnabled = false

// sseTailBytes 是判断 SSE 帧边界要记住的尾部字节数(最长的帧结束符 \r\n\r\n)。
const sseTailBytes = 4

// failureFrameDisposition 是补发终止错误事件这一处置的说明,追加进摘要的错误文本。
const failureFrameDisposition = "已补发终止错误事件"

// streamFailureShape 是客户端协议对应的终止错误帧形态;零值是非补全路径,只能中断连接。
type streamFailureShape int

const (
	noFailureFrame streamFailureShape = iota
	anthropicFailureFrame
	responsesFailureFrame
	chatFailureFrame
)

// openAIFailureShape 按 incomingOpenAIShape 的结果选帧形态;非补全路径返回零值。
func openAIFailureShape(shape string) streamFailureShape {
	switch shape {
	case "/v1/responses":
		return responsesFailureFrame
	case "/v1/chat/completions":
		return chatFailureFrame
	default:
		return noFailureFrame
	}
}

func (host *Host) failureFramesEnabled() bool {
	return streamFailureFramesEnabled || host.streamFailureFramesOverride
}

// trackFrameTail 只在补帧开启且是补全路径时包一层尾部跟踪;否则原样返回,正常路径零改动。
func (host *Host) trackFrameTail(options forwardRequest) (http.ResponseWriter, *frameTailWriter) {
	if !host.failureFramesEnabled() || options.streamFailure == noFailureFrame {
		return options.writer, nil
	}
	tail := &frameTailWriter{ResponseWriter: options.writer}
	return tail, tail
}

// frameTailWriter 原样转发,记下已写字节数与最后 4 个字节,用来判断失败时已写内容
// 是否停在 SSE 帧边界(口径同 sseFrameEndFrom:\n\n 或 \r\n\r\n)。
type frameTailWriter struct {
	http.ResponseWriter
	written int64
	tail    []byte
}

func (writer *frameTailWriter) Write(body []byte) (int, error) {
	written, err := writer.ResponseWriter.Write(body)
	writer.written += int64(written)
	recent := body[:written]
	if len(recent) > sseTailBytes {
		recent = recent[len(recent)-sseTailBytes:]
	}
	writer.tail = append(writer.tail, recent...)
	if extra := len(writer.tail) - sseTailBytes; extra > 0 {
		writer.tail = writer.tail[extra:]
	}
	return written, err
}

func (writer *frameTailWriter) Flush() {
	if flusher, ok := writer.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (writer *frameTailWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }

// atFrameBoundary:还没写任何字节,或已写内容以帧结束符收尾。
func (writer *frameTailWriter) atFrameBoundary() bool {
	return writer.written == 0 || bytes.HasSuffix(writer.tail, []byte("\n\n")) ||
		bytes.HasSuffix(writer.tail, []byte("\r\n\r\n"))
}

// failureFrameAllowed 判定能否补终止错误帧;tail 为 nil 表示补帧关闭或非补全路径。
func failureFrameAllowed(header http.Header, tail *frameTailWriter) bool {
	return tail != nil && plainEventStream(header) && tail.atFrameBoundary()
}

// plainEventStream:响应是事件流且没有压缩编码,写给客户端的字节就是 SSE 原文。
func plainEventStream(header http.Header) bool {
	return isEventStream(header.Get("Content-Type")) && identityEncoding(header)
}

// identityEncoding:没有压缩编码,写给客户端的字节就是正文原文。
func identityEncoding(header http.Header) bool {
	encoding := strings.ToLower(strings.TrimSpace(header.Get("Content-Encoding")))
	return encoding == "" || encoding == "identity"
}

// emitFailureFrame 在允许时写一帧终止错误事件并 Flush;不允许时什么也不写,返回 false。
func emitFailureFrame(options forwardRequest, tail *frameTailWriter, class reqdiag.Class) bool {
	if !failureFrameAllowed(options.writer.Header(), tail) {
		return false
	}
	detail := fmt.Sprintf("已转发 %d 字节，%s", tail.written, class)
	frame := failureFrame(options.streamFailure, selfErrorMessage(selfError{class: class, detail: detail}))
	if frame == nil {
		return false
	}
	_, _ = options.writer.Write(frame)
	if flusher, ok := options.writer.(http.Flusher); ok {
		flusher.Flush()
	}
	return true
}

type failureFrameError struct {
	Type    string `json:"type,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

type failureFrameResponse struct {
	Status string            `json:"status"`
	Error  failureFrameError `json:"error"`
}

type failureFramePayload struct {
	Type     string                `json:"type,omitempty"`
	Response *failureFrameResponse `json:"response,omitempty"`
	Error    *failureFrameError    `json:"error,omitempty"`
}

// failureFrame 按客户端协议拼一帧终止错误事件;非补全路径返回 nil。
// 绝不含 [DONE]、message_stop、response.completed 这类成功终止符。
func failureFrame(shape streamFailureShape, message string) []byte {
	apiError := &failureFrameError{Type: "api_error", Message: message}
	switch shape {
	case anthropicFailureFrame:
		return sseFrame("error", failureFramePayload{Type: "error", Error: apiError})
	case responsesFailureFrame:
		return sseFrame("response.failed", failureFramePayload{Type: "response.failed", Response: &failureFrameResponse{
			Status: "failed", Error: failureFrameError{Code: "server_error", Message: message}}})
	case chatFailureFrame:
		return sseFrame("", failureFramePayload{Error: apiError})
	default:
		return nil
	}
}

func sseFrame(event string, payload failureFramePayload) []byte {
	data, _ := json.Marshal(payload)
	frame := "data: " + string(data) + "\n\n"
	if event != "" {
		frame = "event: " + event + "\n" + frame
	}
	return []byte(frame)
}
