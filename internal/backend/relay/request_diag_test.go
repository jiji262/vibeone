package relay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/reqdiag"
)

// captureRecorder 同步收下 relay 的全部摘要(含成功与客户端取消),便于逐项断言分类。
type captureRecorder struct {
	mu      sync.Mutex
	items   []reqdiag.Summary
	secrets [][]string
}

func (capture *captureRecorder) Record(summary reqdiag.Summary, secrets ...string) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	capture.items = append(capture.items, summary)
	capture.secrets = append(capture.secrets, secrets)
}

func (capture *captureRecorder) only(t *testing.T) reqdiag.Summary {
	t.Helper()
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if len(capture.items) != 1 {
		t.Fatalf("每个请求恰好一条摘要: %#v", capture.items)
	}
	return capture.items[0]
}

func withCapture(host *Host) *captureRecorder {
	capture := &captureRecorder{}
	host.diag = capture
	return capture
}

func TestRelayDiagWriterKeepsFlusherHijacker(t *testing.T) {
	underlying := &optionalResponseWriter{header: make(http.Header)}
	host := &Host{diag: &captureRecorder{}}
	diag := host.beginDiag(underlying, postRelay("/claude/v1/messages", nil), reqdiag.ClientClaudeCode)
	if diag.Unwrap() != underlying {
		t.Fatal("Unwrap 必须返回底层 writer")
	}
	outer := newUsageResponseWriter(diag, nil, relayRequestIdentity{})
	if diagFromWriter(outer) != diag {
		t.Fatal("经 usage writer 也要能找回诊断 writer")
	}
	if err := http.NewResponseController(outer).Flush(); err != nil || !underlying.flushed {
		t.Fatalf("Flush 必须逐层透传: %v", err)
	}
	diag.WriteHeader(http.StatusCreated)
	diag.WriteHeader(http.StatusTeapot)
	if underlying.statusCalls != 2 || diag.status != http.StatusCreated {
		t.Fatalf("每次 WriteHeader 原样透传,只记第一次: calls=%d status=%d", underlying.statusCalls, diag.status)
	}
	if _, _, err := diag.Hijack(); err == nil {
		t.Fatal("底层不支持 Hijack 时应返回错误")
	}
}

func TestRelayDiagWriterHijacksRealConnection(t *testing.T) {
	capture := &captureRecorder{}
	host := &Host{diag: capture}
	handled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handled)
		diag := host.beginDiag(w, r, reqdiag.ClientCodex)
		defer diag.finish()
		conn, buffered, err := newUsageResponseWriter(diag, nil, relayRequestIdentity{}).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer conn.Close()
		_, _ = buffered.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nhi")
		_ = buffered.Flush()
	}))
	defer server.Close()
	response, err := http.Get(server.URL + "/codex/v1/responses")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if string(body) != "hi" {
		t.Fatalf("hijack 后的原始字节应到达客户端: %q", body)
	}
	// 摘要在 handler 返回时才记,客户端收满正文可能更早;接管走的连接 server.Close 也不等。
	select {
	case <-handled:
	case <-time.After(transportTestDeadline):
		t.Fatal("handler 悬挂未返回")
	}
	got := capture.only(t)
	if got.Class != reqdiag.ClassOK || got.Status != http.StatusSwitchingProtocols {
		t.Fatalf("接管连接记为 101/ok: %#v", got)
	}
}

func TestRelayDiagDoesNotAlterSuccessfulStream(t *testing.T) {
	const stream = "event: message_start\ndata: {}\n\nevent: message_stop\ndata: {}\n\n"
	upstream := fixedUpstream(t, fixedUpstreamResponse{http.StatusOK,
		map[string]string{"Content-Type": "text/event-stream", "Request-Id": "req_up"}, stream})
	host := bindClaudeFixture(t, upstream.URL)
	capture := withCapture(host)
	recorder := serveRelay(host, claudeMessagesRequest())
	if recorder.Code != http.StatusOK || recorder.Body.String() != stream || recorder.Header().Get("Request-Id") != "req_up" {
		t.Fatalf("正常响应必须原样到达: %d %q %v", recorder.Code, recorder.Body.String(), recorder.Header())
	}
	for key := range recorder.Header() {
		if strings.HasPrefix(strings.ToLower(key), "x-vibeone") {
			t.Fatalf("正常响应不得带诊断头: %s", key)
		}
	}
	got := capture.only(t)
	if got.Class != reqdiag.ClassOK || got.Status != http.StatusOK || !got.Stream || got.BytesOut != int64(len(stream)) ||
		got.Client != reqdiag.ClientClaudeCode || got.Route != "/claude/v1/messages" || got.RequestID == "" ||
		got.ProviderID == "" || got.Model != "claude-sonnet-4-6" || got.Tier == "" || got.UpstreamHost == "" {
		t.Fatalf("成功摘要字段不全: %#v", got)
	}
}

func TestRelaySummaryConnectFailedVsUpstream502(t *testing.T) {
	closed := bindClaudeFixture(t, closedUpstreamURL(t))
	closedCapture := withCapture(closed)
	serveRelay(closed, claudeMessagesRequest())
	got := closedCapture.only(t)
	if got.Class != reqdiag.ClassConnectFailed || got.Origin != reqdiag.OriginVibeOne || got.Status != http.StatusBadGateway ||
		!strings.Contains(got.Error, "请求上游失败") {
		t.Fatalf("连不上上游应记 connect_failed/vibeone: %#v", got)
	}
	upstream := fixedUpstream(t, fixedUpstreamResponse{http.StatusBadGateway,
		map[string]string{"Content-Type": "text/plain"}, "upstream gateway broke"})
	reachable := bindClaudeFixture(t, upstream.URL)
	reachableCapture := withCapture(reachable)
	serveRelay(reachable, claudeMessagesRequest())
	got = reachableCapture.only(t)
	if got.Class != reqdiag.ClassUpstreamError || got.Origin != reqdiag.OriginUpstream || got.Status != http.StatusBadGateway {
		t.Fatalf("上游自己回 502 应记 upstream_error/upstream: %#v", got)
	}
}

func TestRelaySummaryIdleTimeout(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message_start\ndata: {}\n\n"))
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
	relayOverHTTP(t, host, "/claude/v1/messages", `{"model":"vibeone-sonnet","messages":[]}`)
	got := capture.only(t)
	if got.Class != reqdiag.ClassIdleTimeout || got.Origin != reqdiag.OriginVibeOne || got.Status != http.StatusOK || !got.Stream {
		t.Fatalf("开流后空闲超时应记 idle_timeout: %#v", got)
	}
}

// firstWriteRecorder 在 relay 第一次把字节写给客户端时发信号,用于确定性地在开流后取消。
type firstWriteRecorder struct {
	*httptest.ResponseRecorder
	once    sync.Once
	written chan struct{}
}

func (recorder *firstWriteRecorder) Write(body []byte) (int, error) {
	defer recorder.once.Do(func() { close(recorder.written) })
	return recorder.ResponseRecorder.Write(body)
}

func TestRelaySummaryClientCancelledIsNotConnectFailed(t *testing.T) {
	t.Run("拿到响应头之前取消", func(t *testing.T) {
		upstream, received := blockingUpstream(t)
		host := bindClaudeFixture(t, upstream.URL)
		capture := withCapture(host)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			<-received
			cancel()
		}()
		serveRelayAsync(t, host, claudeMessagesRequest().WithContext(ctx))
		if got := capture.only(t); got.Class != reqdiag.ClassClientCancelled || got.Origin != reqdiag.OriginClient {
			t.Fatalf("客户端取消不能记成连接失败: %#v", got)
		}
	})
	t.Run("开流之后取消", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: ping\ndata: {}\n\n"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		defer upstream.Close()
		host := bindClaudeFixture(t, upstream.URL)
		capture := withCapture(host)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client := &firstWriteRecorder{ResponseRecorder: httptest.NewRecorder(), written: make(chan struct{})}
		done := make(chan struct{})
		go func() {
			host.mux.ServeHTTP(client, claudeMessagesRequest().WithContext(ctx))
			close(done)
		}()
		<-client.written
		cancel()
		select {
		case <-done:
		case <-time.After(transportTestDeadline):
			t.Fatal("handler 悬挂未返回")
		}
		got := capture.only(t)
		if got.Class != reqdiag.ClassClientCancelled || got.Origin != reqdiag.OriginClient || got.Status != http.StatusOK {
			t.Fatalf("开流后客户端取消不能记成上游中断: %#v", got)
		}
	})
}

// 读请求体失败这类最早的自造错误也要有摘要。
func TestRelaySummaryCoversEarlyBodyReadFailure(t *testing.T) {
	host := bindClaudeFixture(t, closedUpstreamURL(t))
	capture := withCapture(host)
	serveRelay(host, postRelay("/claude/v1/messages", failingBody{}))
	got := capture.only(t)
	if got.Class != reqdiag.ClassRequestInvalid || got.Origin != reqdiag.OriginVibeOne || got.Status != http.StatusBadRequest {
		t.Fatalf("读请求体失败应记 request_invalid/vibeone: %#v", got)
	}
}
