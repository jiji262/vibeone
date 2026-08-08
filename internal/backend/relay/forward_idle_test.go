package relay

import (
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
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-sonnet","stream":true,"messages":[]}`))
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		host.mux.ServeHTTP(recorder, request)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("空闲上游未在超时后被切断,handler 悬挂")
	}
	if !strings.Contains(recorder.Body.String(), "message_start") {
		t.Fatalf("超时前已到达的内容应被转发: %q", recorder.Body.String())
	}
}
