package relay

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"cursor/internal/reqdiag"
	"cursor/internal/usage/realtime"
)

const failureFrameMessage = "VibeOne：上游响应中途断开（已转发 3 字节，stream_interrupted）"

// 终止错误帧按客户端协议成形,且绝不含 [DONE]、message_stop、response.completed 这类成功终止符。
func TestFailureFrameShapes(t *testing.T) {
	cases := map[streamFailureShape]string{
		anthropicFailureFrame: "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"" +
			failureFrameMessage + "\"}}\n\n",
		responsesFailureFrame: "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\"," +
			"\"error\":{\"code\":\"server_error\",\"message\":\"" + failureFrameMessage + "\"}}}\n\n",
		chatFailureFrame: "data: {\"error\":{\"type\":\"api_error\",\"message\":\"" + failureFrameMessage + "\"}}\n\n",
	}
	for shape, want := range cases {
		if got := string(failureFrame(shape, failureFrameMessage)); got != want {
			t.Fatalf("形态 %d 的终止错误帧:\n got=%q\nwant=%q", shape, got, want)
		}
	}
	if frame := failureFrame(noFailureFrame, failureFrameMessage); frame != nil {
		t.Fatalf("非补全路径不得成帧: %q", frame)
	}
}

func trackedTail(chunks ...string) *frameTailWriter {
	tail := &frameTailWriter{ResponseWriter: httptest.NewRecorder()}
	for _, chunk := range chunks {
		_, _ = tail.Write([]byte(chunk))
	}
	return tail
}

func TestFrameTailWriterCountsAndForwardsBytes(t *testing.T) {
	recorder := httptest.NewRecorder()
	tail := &frameTailWriter{ResponseWriter: recorder}
	for _, chunk := range []string{strings.Repeat("x", 40) + "\r\n\r", "\n"} {
		_, _ = tail.Write([]byte(chunk))
	}
	if tail.written != 44 || recorder.Body.Len() != 44 || !tail.atFrameBoundary() {
		t.Fatalf("尾部跟踪应跨块识别帧边界并原样转发: written=%d body=%d", tail.written, recorder.Body.Len())
	}
	tail.Flush()
	if !recorder.Flushed || tail.Unwrap() != recorder {
		t.Fatal("Flush 与 Unwrap 必须透传")
	}
}

// 四条全满足才补帧:事件流、无压缩编码、停在帧边界、补帧开启且是补全路径(tail 非 nil)。
func TestFailureFrameAllowedRequiresAllConditions(t *testing.T) {
	sse := http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}
	encoded := func(encoding string) http.Header {
		return http.Header{"Content-Type": {"text/event-stream"}, "Content-Encoding": {encoding}}
	}
	cases := []struct {
		name   string
		header http.Header
		tail   *frameTailWriter
		want   bool
	}{
		{"\\n\\n 结尾", sse, trackedTail("data: {}\n\n"), true},
		{"\\n\\n 跨块", sse, trackedTail("data: {}\n", "\n"), true},
		{"\\r\\n\\r\\n 结尾", sse, trackedTail("data: {}\r\n\r\n"), true},
		{"还没写任何字节", sse, trackedTail(), true},
		{"identity 编码", encoded("identity"), trackedTail("data: {}\n\n"), true},
		{"停在帧中间", sse, trackedTail("data: {\"ty"), false},
		{"只差一个换行", sse, trackedTail("data: {}\n"), false},
		{"gzip 实体", encoded("gzip"), trackedTail("data: {}\n\n"), false},
		{"不是事件流", http.Header{"Content-Type": {"application/json"}}, trackedTail("{}\n\n"), false},
		{"补帧关闭或非补全路径", sse, nil, false},
	}
	for _, tc := range cases {
		if got := failureFrameAllowed(tc.header, tc.tail); got != tc.want {
			t.Errorf("%s: failureFrameAllowed=%v, want %v", tc.name, got, tc.want)
		}
	}
}

// 注入的错误帧会经 usageResponseWriter 进 SSE framer,不得产生用量记录;
// 带 usage 的上游帧作对照,证明这里确实能观察到用量记录。
func TestInjectedErrorFrameProducesNoUsageRecord(t *testing.T) {
	const capacity = 16
	queue := realtime.NewRelayQueue(capacity)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "relay-test", Start: 1, End: capacity})
	frames := []struct {
		provider string
		frame    []byte
	}{
		{"anthropic", failureFrame(anthropicFailureFrame, failureFrameMessage)},
		{"openai", failureFrame(responsesFailureFrame, failureFrameMessage)},
		{"openai", failureFrame(chatFailureFrame, failureFrameMessage)},
		{"anthropic", []byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":5}}\n\n")},
	}
	for _, item := range frames {
		framer := newSSEFramer(observer, relayRequestIdentity{requestID: "req", provider: item.provider}, RelayUsageStageDownstreamSSEFrame)
		framer.Write(item.frame)
		framer.Finish()
	}
	events := receiveAvailable(t, queue, len(frames))
	if usage := payloadsForKind(events, string(RelayUsageStageProviderUsage)); len(usage) != 1 {
		t.Fatalf("只有对照帧应产生用量记录,得到 %d 条: %q", len(usage), usage)
	}
}

func enableFailureFrames(host *Host) *Host {
	host.streamFailureFramesOverride = true
	return host
}

func bindLocalCodexLoggedIn(t *testing.T, url string) *Host {
	loginLocalCodexFixture(t)
	return bindLocalCodexFixture(t, url)
}

// 补帧开启(仅测试可开)时:停在帧边界的中途失败补一帧协议对应的终止错误事件后正常结束。
func TestFailureFramesEmitProtocolShapedEvent(t *testing.T) {
	cases := []struct {
		name, path, prefix string
		bind               func(t *testing.T, url string) *Host
		shape              streamFailureShape
	}{
		{"claude", "/claude/v1/messages", "event: message_start\ndata: {}\n\n", bindClaudeFixture, anthropicFailureFrame},
		{"codex responses", "/codex/v1/responses", "event: response.created\ndata: {}\n\n", bindCodexResponses, responsesFailureFrame},
		{"codex chat", "/codex/v1/chat/completions", "data: {\"choices\":[]}\n\n", func(t *testing.T, url string) *Host {
			return bindCodexFixture(t, url, "/v1/chat/completions")
		}, chatFailureFrame},
		{"本机 Codex 账号", "/codex/responses", "event: response.created\ndata: {}\n\n", bindLocalCodexLoggedIn, responsesFailureFrame},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := enableFailureFrames(tc.bind(t, interruptingUpstream(t, sseUpstream(tc.prefix)).URL))
			capture := withCapture(host)
			body := codexStreamBody
			if tc.shape == anthropicFailureFrame {
				body = claudeStreamBody
			}
			got := relayOverHTTP(t, host, tc.path, body)
			message := selfErrorMessage(selfError{class: reqdiag.ClassStreamInterrupted,
				detail: "已转发 " + strconv.Itoa(len(tc.prefix)) + " 字节，stream_interrupted"})
			want := tc.prefix + string(failureFrame(tc.shape, message))
			if got.status != http.StatusOK || got.readErr != nil || got.body != want {
				t.Fatalf("应补一帧终止错误事件后正常结束:\n got=%q err=%v\nwant=%q", got.body, got.readErr, want)
			}
			if summary := capture.only(t); !strings.Contains(summary.Error, failureFrameDisposition) {
				t.Fatalf("摘要应记补帧处置: %#v", summary)
			}
		})
	}
}

// 补帧开启时,确实没收完却不能补帧的仍中断连接:在帧中间插事件会被拼进半截 data 行,
// JSON 正文不是事件流,插事件只会弄坏它。
func TestFailureFramesStillAbortWhenUnsafe(t *testing.T) {
	cases := []struct {
		name, prefix string
		headers      map[string]string
	}{
		{"停在帧中间", "event: message_start\ndata: {\"ty", map[string]string{"Content-Type": "text/event-stream"}},
		{"截断的 JSON 正文", "{\"id\":\"msg_1\",\"content\":[", map[string]string{"Content-Type": "application/json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := interruptingUpstream(t, fixedUpstreamResponse{http.StatusOK, tc.headers, tc.prefix})
			host := enableFailureFrames(bindClaudeFixture(t, upstream.URL))
			assertAborted(t, relayOverHTTP(t, host, "/claude/v1/messages", claudeStreamBody), tc.prefix)
		})
	}
}

// 补帧开启时,识别不了是否收完的流既不补帧(压缩实体里插明文会损坏实体,非补全路径不知道协议)
// 也不中断,与 main 一样原样收尾。
func TestFailureFramesNeverTouchUnrecognisedBodies(t *testing.T) {
	cases := []struct {
		name, path, prefix string
		headers            map[string]string
	}{
		{"gzip 实体", "/claude/v1/messages", "event: message_start\ndata: {}\n\n",
			map[string]string{"Content-Type": "text/event-stream", "Content-Encoding": "gzip"}},
		{"非补全路径的事件流", "/claude/v1/messages/count_tokens", "data: {}\n\n",
			map[string]string{"Content-Type": "text/event-stream"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := interruptingUpstream(t, fixedUpstreamResponse{http.StatusOK, tc.headers, tc.prefix})
			host := enableFailureFrames(bindClaudeFixture(t, upstream.URL))
			got := relayOverHTTP(t, host, tc.path, claudeStreamBody)
			if got.status != http.StatusOK || got.body != tc.prefix || got.readErr != nil {
				t.Fatalf("识别不了的流应原样收尾、不补帧: status=%d body=%q err=%v", got.status, got.body, got.readErr)
			}
		})
	}
}
