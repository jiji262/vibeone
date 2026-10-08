package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"cursor/internal/reqdiag"
)

// terminalCase 是一条「协议已收口」的直通流:body 已含客户端协议的终止事件。
type terminalCase struct {
	name, path, request, body string
	bind                      func(t *testing.T, url string) *Host
}

func bindCodexChat(t *testing.T, url string) *Host {
	return bindCodexFixture(t, url, "/v1/chat/completions")
}

func completedStreamCases() []terminalCase {
	return []terminalCase{
		{"claude message_stop", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\ndata: {}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", bindClaudeFixture},
		{"claude error 事件", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\ndata: {}\n\nevent: error\ndata: {\"type\":\"error\"}\n\n", bindClaudeFixture},
		{"claude CRLF", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\r\ndata: {}\r\n\r\nevent: message_stop\r\ndata: {}\r\n\r\n", bindClaudeFixture},
		{"codex response.completed", "/codex/v1/responses", codexStreamBody,
			"event: response.created\ndata: {}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\"}\n\n", bindCodexResponses},
		{"codex response.failed", "/codex/v1/responses", codexStreamBody,
			"event: response.created\ndata: {}\n\nevent: response.failed\ndata: {}\n\n", bindCodexResponses},
		{"codex 只有 data 的 response.incomplete", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: {\"type\":\"response.incomplete\",\"response\":{}}\n\n", bindCodexResponses},
		{"codex chat [DONE]", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[]}\n\ndata: [DONE]\n\n", bindCodexChat},
		{"codex 超长 response.completed 靠 event 行识别", "/codex/v1/responses", codexStreamBody,
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"pad\":\"" +
				strings.Repeat("x", maxTerminalLineBytes) + "\"}\n\n", bindCodexResponses},
	}
}

// 回归钉子(对齐 main):终止事件已完整写给客户端后,上游不写 chunked 终止块就断开,
// 客户端照旧读到正常结束,摘要按正常结束记 ok,不算流中断。
func TestDirectStreamCompletedThenUncleanCloseEndsCleanly(t *testing.T) {
	for _, tc := range completedStreamCases() {
		t.Run(tc.name, func(t *testing.T) {
			host := tc.bind(t, interruptingUpstream(t, sseUpstream(tc.body)).URL)
			capture := withCapture(host)
			got := relayOverHTTP(t, host, tc.path, tc.request)
			if got.status != http.StatusOK || got.body != tc.body || got.readErr != nil {
				t.Fatalf("已收口的流必须正常结束: status=%d body=%q err=%v", got.status, got.body, got.readErr)
			}
			if summary := capture.only(t); summary.Class != reqdiag.ClassOK || summary.Error != "" {
				t.Fatalf("已收口的流记 ok: %#v", summary)
			}
		})
	}
}

func TestLocalCodexStreamCompletedThenUncleanCloseEndsCleanly(t *testing.T) {
	const body = "event: response.created\ndata: {}\n\nevent: response.completed\ndata: {}\n\n"
	loginLocalCodexFixture(t)
	host := bindLocalCodexFixture(t, interruptingUpstream(t, sseUpstream(body)).URL)
	got := relayOverHTTP(t, host, "/codex/responses", codexStreamBody)
	if got.status != http.StatusOK || got.body != body || got.readErr != nil {
		t.Fatalf("已收口的流必须正常结束: status=%d body=%q err=%v", got.status, got.body, got.readErr)
	}
}

// 终止事件之后上游既不断开也不再发字节,空闲看门狗切断上游:与 main 一样正常结束。
func TestDirectStreamIdleAfterTerminalEndsCleanly(t *testing.T) {
	const body = "event: message_start\ndata: {}\n\nevent: message_stop\ndata: {}\n\n"
	release := make(chan struct{})
	defer close(release)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	host := bindClaudeFixture(t, upstream.URL)
	host.idleTimeoutOverride = 200 * time.Millisecond
	capture := withCapture(host)
	got := relayOverHTTP(t, host, "/claude/v1/messages", claudeStreamBody)
	if got.status != http.StatusOK || got.body != body || got.readErr != nil {
		t.Fatalf("终止事件后的空闲超时按正常结束: status=%d body=%q err=%v", got.status, got.body, got.readErr)
	}
	if summary := capture.only(t); summary.Class != reqdiag.ClassOK {
		t.Fatalf("终止事件后的空闲超时记 ok: %#v", summary)
	}
}

// 非事件流按 Content-Length 收完后上游断开:读正文本就拿到 EOF,与 main 一致正常结束。
func TestDirectBodyCompleteByContentLengthThenCloseEndsCleanly(t *testing.T) {
	const body = `{"id":"msg_1","type":"message"}`
	host := bindClaudeFixture(t, interruptingUpstream(t, fixedUpstreamResponse{http.StatusOK, map[string]string{
		"Content-Type": "application/json", "Content-Length": strconv.Itoa(len(body))}, body}).URL)
	capture := withCapture(host)
	got := relayOverHTTP(t, host, "/claude/v1/messages", `{"model":"vibeone-sonnet","messages":[]}`)
	if got.status != http.StatusOK || got.body != body || got.readErr != nil {
		t.Fatalf("按 Content-Length 收完的正文必须正常结束: status=%d body=%q err=%v", got.status, got.body, got.readErr)
	}
	if summary := capture.only(t); summary.Class != reqdiag.ClassOK {
		t.Fatalf("按 Content-Length 收完记 ok: %#v", summary)
	}
}

// 真正被截断的流仍要中断:终止事件的帧没写完、正文里只是提到终止事件名、别家协议的终止事件,
// 都不算已收口。
func TestDirectStreamTerminalLookalikesStillAbort(t *testing.T) {
	cases := []terminalCase{
		{"终止帧没有空行收尾", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\ndata: {}\n\nevent: message_stop\ndata: {}\n", bindClaudeFixture},
		{"正文提到 message_stop", "/claude/v1/messages", claudeStreamBody,
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"event: message_stop\"}}\n\n", bindClaudeFixture},
		{"delta 里的 response.completed", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"type\\\":\\\"response.completed\\\"}\"}\n\n", bindCodexResponses},
		{"responses 流里的 message_stop", "/codex/v1/responses", codexStreamBody,
			"event: message_stop\ndata: {}\n\n", bindCodexResponses},
		{"chat 流里的 response.completed", "/codex/v1/chat/completions", codexStreamBody,
			"event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n", bindCodexChat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := tc.bind(t, interruptingUpstream(t, sseUpstream(tc.body)).URL)
			capture := withCapture(host)
			assertAborted(t, relayOverHTTP(t, host, tc.path, tc.request), tc.body)
			if summary := capture.only(t); summary.Class != reqdiag.ClassStreamInterrupted {
				t.Fatalf("未收口的流记流中断: %#v", summary)
			}
		})
	}
}

// 压缩过的事件流看不到终止事件,保守地照旧中断(只是没法识别,不是判定为截断)。
func TestDirectStreamCompressedStillAborts(t *testing.T) {
	const body = "event: message_stop\ndata: {}\n\n"
	host := bindClaudeFixture(t, interruptingUpstream(t, fixedUpstreamResponse{http.StatusOK, map[string]string{
		"Content-Type": "text/event-stream", "Content-Encoding": "gzip"}, body}).URL)
	got := relayOverHTTP(t, host, "/claude/v1/messages", claudeStreamBody)
	if got.readErr == nil || !strings.Contains(got.body, "message_stop") {
		t.Fatalf("压缩事件流无法识别终止事件,应照旧中断: body=%q err=%v", got.body, got.readErr)
	}
}
