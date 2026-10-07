package relay

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cursor/internal/reqdiag"
)

// relayHTTPResult 是经真实 HTTP 连接从 relay 读到的响应;readErr 是读正文的结果。
type relayHTTPResult struct {
	status  int
	header  http.Header
	body    string
	readErr error
}

// relayOverHTTP 经 httptest.NewServer 调用 relay:handler 中断连接(http.ErrAbortHandler)
// 只有 net/http 服务端会回收,直调 mux 会让 panic 打死测试进程。
func relayOverHTTP(t *testing.T, host *Host, path string, body string) relayHTTPResult {
	t.Helper()
	server := httptest.NewServer(host.mux)
	t.Cleanup(server.Close)
	transport := &http.Transport{DisableCompression: true}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: transportTestDeadline}
	response, err := client.Post(server.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("请求 relay: %v", err)
	}
	defer response.Body.Close()
	data, readErr := io.ReadAll(response.Body)
	return relayHTTPResult{status: response.StatusCode, header: response.Header, body: string(data), readErr: readErr}
}

// interruptingUpstream 按给定状态与头写出 body 并 Flush,随后中断连接(不写 chunked 终止块)。
func interruptingUpstream(t *testing.T, response fixedUpstreamResponse) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for key, value := range response.headers {
			w.Header().Set(key, value)
		}
		w.WriteHeader(response.status)
		_, _ = io.WriteString(w, response.body)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

// streamingUpstream 逐帧写出并 Flush(chunked),最后正常结束。
func streamingUpstream(t *testing.T, frames ...string) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range frames {
			_, _ = io.WriteString(w, frame)
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

func sseUpstream(body string) fixedUpstreamResponse {
	return fixedUpstreamResponse{http.StatusOK, map[string]string{"Content-Type": "text/event-stream"}, body}
}

func bindCodexResponses(t *testing.T, url string) *Host {
	return bindCodexFixture(t, url, "/v1/responses")
}

const (
	claudeStreamBody   = `{"model":"vibeone-sonnet","stream":true,"messages":[]}`
	codexStreamBody    = `{"model":"vibeone-main","input":"hi","stream":true}`
	abortedDisposition = "已中断与客户端的连接"
)

// assertAborted:客户端先收到中断前已转发的字节,随后读到连接中断,而不是正常结束。
func assertAborted(t *testing.T, got relayHTTPResult, prefix string) {
	t.Helper()
	if got.status != http.StatusOK || got.body != prefix || !errors.Is(got.readErr, io.ErrUnexpectedEOF) {
		t.Fatalf("上游中途失败应中断客户端连接: status=%d body=%q err=%v", got.status, got.body, got.readErr)
	}
	for _, marker := range []string{"event: error", "response.failed", "message_stop", "response.completed", "[DONE]"} {
		if strings.Contains(got.body, marker) && !strings.Contains(prefix, marker) {
			t.Fatalf("保守模式不得补任何终止帧(%s): %q", marker, got.body)
		}
	}
}

// 旧行为钉子:上游正常结束的流经真实连接逐字节到达,读正文无错误,摘要记 ok。
func TestDirectStreamCleanEOFUnchanged(t *testing.T) {
	cases := []struct {
		name, path, body string
		bind             func(t *testing.T, url string) *Host
		frames           []string
	}{
		{"claude", "/claude/v1/messages", claudeStreamBody, bindClaudeFixture,
			[]string{"event: message_start\ndata: {}\n\n", "event: message_stop\ndata: {}\n\n"}},
		{"codex", "/codex/v1/responses", codexStreamBody, bindCodexResponses,
			[]string{"event: response.created\ndata: {}\n\n", "event: response.completed\ndata: {}\n\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := tc.bind(t, streamingUpstream(t, tc.frames...).URL)
			capture := withCapture(host)
			got := relayOverHTTP(t, host, tc.path, tc.body)
			want := strings.Join(tc.frames, "")
			if got.status != http.StatusOK || got.body != want || got.readErr != nil ||
				got.header.Get("Content-Type") != "text/event-stream" {
				t.Fatalf("正常结束的流必须原样到达: status=%d body=%q err=%v", got.status, got.body, got.readErr)
			}
			if summary := capture.only(t); summary.Class != reqdiag.ClassOK || summary.Error != "" {
				t.Fatalf("正常结束记 ok: %#v", summary)
			}
		})
	}
}

// 旧行为钉子:上游本就回了错误状态时,错误体读一半断开仍按改动前原样结束,不中断连接。
func TestDirectStreamUpstreamErrorStatusInterruptedUnchanged(t *testing.T) {
	const partial = `{"type":"error","error":{"type":"api_error","mess`
	upstream := interruptingUpstream(t, fixedUpstreamResponse{http.StatusInternalServerError,
		map[string]string{"Content-Type": "application/json"}, partial})
	host := bindClaudeFixture(t, upstream.URL)
	got := relayOverHTTP(t, host, "/claude/v1/messages", claudeStreamBody)
	if got.status != http.StatusInternalServerError || got.body != partial || got.readErr != nil {
		t.Fatalf("非 2xx 透传不动: status=%d body=%q err=%v", got.status, got.body, got.readErr)
	}
}

func TestClaudeDirectStreamInterruptedAtFrameBoundaryAborts(t *testing.T) {
	const prefix = "event: message_start\ndata: {}\n\n"
	host := bindClaudeFixture(t, interruptingUpstream(t, sseUpstream(prefix)).URL)
	capture := withCapture(host)
	assertAborted(t, relayOverHTTP(t, host, "/claude/v1/messages", claudeStreamBody), prefix)
	got := capture.only(t)
	if got.Class != reqdiag.ClassStreamInterrupted || !strings.Contains(got.Error, abortedDisposition) {
		t.Fatalf("摘要应记流中断与处置方式: %#v", got)
	}
}

func TestCodexDirectStreamInterruptedAborts(t *testing.T) {
	const prefix = "event: response.created\ndata: {}\n\n"
	t.Run("API Key 渠道 responses", func(t *testing.T) {
		host := bindCodexResponses(t, interruptingUpstream(t, sseUpstream(prefix)).URL)
		assertAborted(t, relayOverHTTP(t, host, "/codex/v1/responses", codexStreamBody), prefix)
	})
	t.Run("API Key 渠道 chat", func(t *testing.T) {
		const chatPrefix = "data: {\"choices\":[]}\n\n"
		host := bindCodexFixture(t, interruptingUpstream(t, sseUpstream(chatPrefix)).URL, "/v1/chat/completions")
		assertAborted(t, relayOverHTTP(t, host, "/codex/v1/chat/completions", codexStreamBody), chatPrefix)
	})
	t.Run("本机 Codex 账号", func(t *testing.T) {
		loginLocalCodexFixture(t)
		host := bindLocalCodexFixture(t, interruptingUpstream(t, sseUpstream(prefix)).URL)
		assertAborted(t, relayOverHTTP(t, host, "/codex/responses", codexStreamBody), prefix)
	})
}

// 空闲超时与客户端取消都表现为 ctx 取消:先认看门狗,空闲超时同样中断连接并记 idle_timeout。
func TestDirectStreamIdleTimeoutReason(t *testing.T) {
	const prefix = "event: message_start\ndata: {}\n\n"
	release := make(chan struct{})
	defer close(release)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, prefix)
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
	assertAborted(t, relayOverHTTP(t, host, "/claude/v1/messages", claudeStreamBody), prefix)
	got := capture.only(t)
	if got.Class != reqdiag.ClassIdleTimeout || got.Origin != reqdiag.OriginVibeOne || !strings.Contains(got.Error, abortedDisposition) {
		t.Fatalf("空闲超时应记 idle_timeout/vibeone 与处置方式: %#v", got)
	}
}
