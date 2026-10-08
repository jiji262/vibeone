package relay

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestForwardCutsIdleUpstream 验证直通转发接入空闲兜底:上游发出首块后
// 挂死不再产出内容,relay 必须在超时后主动切断,handler 不得永久悬挂。
func TestForwardCutsIdleUpstream(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte("event: message_start\ndata: {}\n\n"))
		flusher.Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()

	host := bindClaudeFixture(t, upstream.URL)
	host.idleTimeoutOverride = 200 * time.Millisecond
	// 空闲超时会中断客户端连接,必须经真实 HTTP 服务调用;客户端超时即视为 handler 悬挂。
	got := relayOverHTTP(t, host, "/claude/v1/messages", `{"model":"vibeone-sonnet","stream":true,"messages":[]}`)
	if got.readErr != nil && !errors.Is(got.readErr, io.ErrUnexpectedEOF) {
		t.Fatalf("空闲上游未在超时后被切断,handler 悬挂: %v", got.readErr)
	}
	if !strings.Contains(got.body, "message_start") {
		t.Fatalf("超时前已到达的内容应被转发: %q", got.body)
	}
}
