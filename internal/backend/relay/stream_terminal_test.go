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

// overflowPad 让所在的行超过逐行识别的缓存上限。
var overflowPad = strings.Repeat("x", maxTerminalLineBytes)

// chatDeltaFrame 是 chat 流里一个还没结束的增量块(OpenAI 每块都带 "finish_reason":null)。
const chatDeltaFrame = "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\n"

func completedStreamCases() []terminalCase {
	return []terminalCase{
		{"claude message_stop", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\ndata: {}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", bindClaudeFixture},
		{"claude error 事件", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\ndata: {}\n\nevent: error\ndata: {\"type\":\"error\"}\n\n", bindClaudeFixture},
		{"claude CRLF", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\r\ndata: {}\r\n\r\nevent: message_stop\r\ndata: {}\r\n\r\n", bindClaudeFixture},
		{"claude 只用 CR 换行", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\rdata: {}\r\revent: message_stop\rdata: {\"type\":\"message_stop\"}\r\r", bindClaudeFixture},
		{"codex response.completed", "/codex/v1/responses", codexStreamBody,
			"event: response.created\ndata: {}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\"}\n\n", bindCodexResponses},
		{"codex response.failed", "/codex/v1/responses", codexStreamBody,
			"event: response.created\ndata: {}\n\nevent: response.failed\ndata: {}\n\n", bindCodexResponses},
		{"codex error 事件", "/codex/v1/responses", codexStreamBody,
			"event: response.created\ndata: {}\n\nevent: error\ndata: {\"type\":\"error\",\"code\":\"server_error\"}\n\n", bindCodexResponses},
		{"codex 只有 data 的 error 事件", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: {\"type\":\"error\",\"code\":\"server_error\"}\n\n", bindCodexResponses},
		{"codex 只有 data 的 response.incomplete", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: {\"type\":\"response.incomplete\",\"response\":{}}\n\n", bindCodexResponses},
		{"codex responses 以顶层 error 结束(无 type)", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: {\"error\":{\"message\":\"boom\"}}\n\n", bindCodexResponses},
		{"codex responses 以 [DONE] 结束", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: [DONE]\n\n", bindCodexResponses},
		{"codex chat [DONE]", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[]}\n\ndata: [DONE]\n\n", bindCodexChat},
		{"codex chat 只有 finish_reason", "/codex/v1/chat/completions", codexStreamBody,
			chatDeltaFrame + "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n", bindCodexChat},
		{"codex chat finish_reason 之后的 usage 块", "/codex/v1/chat/completions", codexStreamBody,
			chatDeltaFrame + "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n\n", bindCodexChat},
		{"codex chat 多个 choice 同一块结束", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"},{\"index\":1,\"finish_reason\":\"length\"}]}\n\n", bindCodexChat},
		{"codex chat 以 error 块结束(无 [DONE])", "/codex/v1/chat/completions", codexStreamBody,
			chatDeltaFrame + "data: {\"error\":{\"message\":\"boom\"}}\n\n", bindCodexChat},
		{"codex 超长 response.completed 靠 event 行识别", "/codex/v1/responses", codexStreamBody,
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"pad\":\"" +
				overflowPad + "\"}\n\n", bindCodexResponses},
		{"codex 只有 data 的超长 response.completed", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":\"" +
				overflowPad + "\"}}\n\n", bindCodexResponses},
		{"codex 只有 data 的超长 response.completed、type 不是首个字段", "/codex/v1/responses", codexStreamBody,
			"data: {\"sequence_number\":3,\"type\":\"response.completed\",\"response\":{\"output\":\"" +
				overflowPad + "\"}}\n\n", bindCodexResponses},
		{"codex 只有 data、response.completed 分成多行 data", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: {\ndata: \"type\":\"response.completed\",\ndata: \"response\":{}}\n\n", bindCodexResponses},
		{"codex chat finish_reason 块分成多行 data", "/codex/v1/chat/completions", codexStreamBody,
			chatDeltaFrame + "data: {\"choices\":[{\"index\":0,\"delta\":{},\ndata: \"finish_reason\":\"stop\"}]}\n\n", bindCodexChat},
	}
}

// holdingUpstream 写出 body 并 Flush 后既不断开也不再发字节,等空闲看门狗切断上游。
func holdingUpstream(t *testing.T, response fixedUpstreamResponse) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for key, value := range response.headers {
			w.Header().Set(key, value)
		}
		w.WriteHeader(response.status)
		_, _ = io.WriteString(w, response.body)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		upstream.Close()
	})
	return upstream
}

// streamEnding 是上游写完 body 之后的一种异常收尾;class 是正文没收完或判断不了时摘要的分类。
type streamEnding struct {
	name     string
	upstream func(t *testing.T, response fixedUpstreamResponse) *httptest.Server
	class    reqdiag.Class
}

// abnormalEndings 是本分支可能与 main 结局不同的两种收尾:不写 chunked 终止块就断开、
// 空闲看门狗切断上游。上游正常结束由 TestDirectStreamCleanEOFUnchanged 覆盖。
var abnormalEndings = []streamEnding{
	{"不干净断开", interruptingUpstream, reqdiag.ClassStreamInterrupted},
	{"空闲超时", holdingUpstream, reqdiag.ClassIdleTimeout},
}

// relayWithEnding 让上游写完 tc.body 后按 ending 收尾,经真实连接取回响应与唯一一条摘要。
func relayWithEnding(t *testing.T, tc terminalCase, ending streamEnding) (relayHTTPResult, reqdiag.Summary) {
	t.Helper()
	host := tc.bind(t, ending.upstream(t, sseUpstream(tc.body)).URL)
	host.idleTimeoutOverride = 200 * time.Millisecond
	capture := withCapture(host)
	got := relayOverHTTP(t, host, tc.path, tc.request)
	return got, capture.only(t)
}

// 回归钉子(对齐 main):终止事件已完整写给客户端后,上游不写 chunked 终止块就断开,
// 或既不断开也不再发字节直到空闲看门狗切断,客户端照旧读到正常结束,摘要按正常结束记 ok。
func TestDirectStreamCompletedThenAbnormalEndEndsCleanly(t *testing.T) {
	for _, ending := range abnormalEndings {
		for _, tc := range completedStreamCases() {
			t.Run(ending.name+"/"+tc.name, func(t *testing.T) {
				got, summary := relayWithEnding(t, tc, ending)
				if got.status != http.StatusOK || got.body != tc.body || got.readErr != nil {
					t.Fatalf("已收口的流必须正常结束: status=%d body=%q err=%v", got.status, got.body, got.readErr)
				}
				if summary.Class != reqdiag.ClassOK || summary.Error != "" {
					t.Fatalf("已收口的流记 ok: %#v", summary)
				}
			})
		}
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

// 真正被截断的流仍要中断:正文里只是提到终止事件名、别家协议的终止事件、
// 还没写到终止事件,都不算已收口。
func TestDirectStreamTerminalLookalikesStillAbort(t *testing.T) {
	cases := []terminalCase{
		{"CR 换行的流停在终止事件之前", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\rdata: {}\r\r", bindClaudeFixture},
		{"正文提到 message_stop", "/claude/v1/messages", claudeStreamBody,
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"event: message_stop\"}}\n\n", bindClaudeFixture},
		{"delta 里的 response.completed", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"type\\\":\\\"response.completed\\\"}\"}\n\n", bindCodexResponses},
		{"responses 增量文本里的 error", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\"error\"}\n\n", bindCodexResponses},
		{"responses 流里的 message_stop", "/codex/v1/responses", codexStreamBody,
			"event: message_stop\ndata: {}\n\n", bindCodexResponses},
		{"chat 流里的 response.completed", "/codex/v1/chat/completions", codexStreamBody,
			"event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n", bindCodexChat},
		{"chat finish_reason 为 null", "/codex/v1/chat/completions", codexStreamBody, chatDeltaFrame, bindCodexChat},
		{"chat finish_reason 为空串", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"\"}]}\n\n", bindCodexChat},
		{"chat 只有部分 choice 结束", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"},{\"index\":1,\"finish_reason\":null}]}\n\n", bindCodexChat},
		{"chat 的 error 为 null", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"error\":null,\"choices\":[{\"index\":0,\"delta\":{\"content\":\"error\"},\"finish_reason\":null}]}\n\n", bindCodexChat},
		{"chat 增量文本里的 finish_reason", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"\\\"finish_reason\\\":\\\"stop\\\"\"},\"finish_reason\":null}]}\n\n", bindCodexChat},
		{"只有 data 的超长非终止事件", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.output_text.done\",\"text\":\"" + overflowPad + " response.completed\"}\n\n", bindCodexResponses},
		{"多行 data 的增量帧", "/codex/v1/responses", codexStreamBody,
			"data: {\ndata: \"type\":\"response.output_text.delta\",\ndata: \"delta\":\"hi\"}\n\n", bindCodexResponses},
		{"多行 data 里单看一行像终止事件", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\ndata: {\"type\":\"response.completed\"}}\n\n", bindCodexResponses},
		{"chat 多行 data 的未结束块", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\ndata: \"finish_reason\":null}]}\n\n", bindCodexChat},
	}
	for _, ending := range abnormalEndings {
		for _, tc := range cases {
			t.Run(ending.name+"/"+tc.name, func(t *testing.T) {
				got, summary := relayWithEnding(t, tc, ending)
				assertAborted(t, got, tc.body)
				if summary.Class != ending.class || !strings.Contains(summary.Error, abortedDisposition) {
					t.Fatalf("未收口的流记 %s 与处置方式: %#v", ending.class, summary)
				}
			})
		}
	}
}

// 判断不了正文是否完整时与 main 一样原样收尾:不中断连接,摘要如实记上游读失败并注明未中断。
func TestDirectStreamUndecidableEndsLikeMain(t *testing.T) {
	cases := []terminalCase{
		{"终止帧没有空行收尾", "/claude/v1/messages", claudeStreamBody,
			"event: message_start\ndata: {}\n\nevent: message_stop\ndata: {}\n", bindClaudeFixture},
		{"chat [DONE] 之后只有一个换行", "/codex/v1/chat/completions", codexStreamBody,
			chatDeltaFrame + "data: [DONE]\n", bindCodexChat},
		{"超长 data 行的 type 在缓存上限之外", "/codex/v1/responses", codexStreamBody,
			"data: {\"response\":{\"output\":\"" + overflowPad + "\"},\"type\":\"response.completed\"}\n\n", bindCodexResponses},
		{"chat 超长块读不出 finish_reason", "/codex/v1/chat/completions", codexStreamBody,
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"" + overflowPad + "\"},\"finish_reason\":\"stop\"}]}\n\n", bindCodexChat},
		{"多行 data 的终止帧没有空行收尾", "/codex/v1/responses", codexStreamBody,
			"data: {\"type\":\"response.created\"}\n\ndata: {\ndata: \"type\":\"response.completed\"}\n", bindCodexResponses},
	}
	for _, ending := range abnormalEndings {
		for _, tc := range cases {
			t.Run(ending.name+"/"+tc.name, func(t *testing.T) {
				got, summary := relayWithEnding(t, tc, ending)
				if got.status != http.StatusOK || got.body != tc.body || got.readErr != nil {
					t.Fatalf("判断不了时与 main 一样正常结束: status=%d err=%v", got.status, got.readErr)
				}
				if summary.Class != ending.class || strings.Contains(summary.Error, abortedDisposition) ||
					!strings.Contains(summary.Error, unknownBodyDisposition) {
					t.Fatalf("摘要如实记 %s、注明未中断: %#v", ending.class, summary)
				}
			})
		}
	}
}
