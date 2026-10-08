package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const transportTestDeadline = 5 * time.Second

// blockingUpstream 收到请求后先通知 received,再挂起直到客户端断开或测试结束,永不回响应头。
func blockingUpstream(t *testing.T) (*httptest.Server, <-chan struct{}) {
	t.Helper()
	received := make(chan struct{}, 1)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		upstream.Close()
	})
	return upstream, received
}

func serveRelayAsync(t *testing.T, host *Host, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		host.mux.ServeHTTP(recorder, request)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(transportTestDeadline):
		t.Fatal("handler 悬挂未返回")
	}
	return recorder
}

func claudeMessagesRequest() *http.Request {
	return postRelay("/claude/v1/messages", strings.NewReader(`{"model":"vibeone-sonnet","messages":[]}`))
}

func TestForwardDistinguishesConnectFailedIdleAndClientCancel(t *testing.T) {
	t.Run("connect_failed 写明拒连", func(t *testing.T) {
		host := bindClaudeFixture(t, closedUpstreamURL(t))
		recorder := serveRelay(host, claudeMessagesRequest())
		assertSelfError(t, recorder, selfErrorExpect{http.StatusBadGateway, "connect_failed", "anthropic", "请求上游失败: "})
		message := decodeRelayError(t, recorder).Error.Message
		if !strings.HasPrefix(message, "VibeOne：连不上上游，对方拒绝连接（请求上游失败: ") {
			t.Fatalf("拒连应写明成因: %q", message)
		}
	})
	t.Run("首字节前空闲超时", func(t *testing.T) {
		upstream, _ := blockingUpstream(t)
		host := bindClaudeFixture(t, upstream.URL)
		host.idleTimeoutOverride = 200 * time.Millisecond
		recorder := serveRelayAsync(t, host, claudeMessagesRequest())
		assertSelfError(t, recorder, selfErrorExpect{http.StatusBadGateway, "idle_timeout", "anthropic",
			"请求上游失败: provider stream idle timeout"})
	})
	t.Run("客户端取消不算连接失败", func(t *testing.T) {
		upstream, received := blockingUpstream(t)
		host := bindClaudeFixture(t, upstream.URL)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			<-received
			cancel()
		}()
		recorder := serveRelayAsync(t, host, claudeMessagesRequest().WithContext(ctx))
		assertSelfError(t, recorder, selfErrorExpect{http.StatusBadGateway, "client_cancelled", "anthropic", "请求上游失败: "})
	})
}

func TestConvertedForwardDistinguishesIdleTimeout(t *testing.T) {
	upstream, _ := blockingUpstream(t)
	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	host.idleTimeoutOverride = 200 * time.Millisecond
	request := postRelay("/codex/v1/responses", strings.NewReader(`{"model":"vibeone-main","input":"hi"}`))
	recorder := serveRelayAsync(t, host, request)
	assertSelfError(t, recorder, selfErrorExpect{http.StatusBadGateway, "idle_timeout", "openai",
		"请求上游失败: provider stream idle timeout"})
}
