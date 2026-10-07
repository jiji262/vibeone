package relay

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// headerRecorder 记下上游收到的请求头;同一个假上游可能被并发命中,加锁。
type headerRecorder struct {
	mu      sync.Mutex
	headers []http.Header
}

func (recorder *headerRecorder) last(t *testing.T) http.Header {
	t.Helper()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.headers) == 0 {
		t.Fatal("上游没有收到请求")
	}
	return recorder.headers[len(recorder.headers)-1]
}

// newHeaderUpstream 记录请求头并回一个固定 JSON;WebSocket 握手回 400 免去帧处理。
func newHeaderUpstream(t *testing.T, body string) (*httptest.Server, *headerRecorder) {
	t.Helper()
	recorder := &headerRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.mu.Lock()
		recorder.headers = append(recorder.headers, r.Header.Clone())
		recorder.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if isWebSocketUpgrade(r) {
			w.WriteHeader(http.StatusBadRequest)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, recorder
}

func TestCopyHeadersStripCookie(t *testing.T) {
	source := http.Header{"Cookie": {"session=abc"}, "X-Test": {"ok"}}
	forwarded := make(http.Header)
	copyForwardHeaders(forwarded, source)
	webSocket := make(http.Header)
	copyWebSocketHeaders(webSocket, source)
	for name, header := range map[string]http.Header{"直通": forwarded, "WebSocket": webSocket} {
		if header.Get("Cookie") != "" || header.Get("X-Test") != "ok" {
			t.Fatalf("%s 转发头应剥掉 Cookie、保留其余: %#v", name, header)
		}
	}
}

// TestCopyForwardHeadersKeepsCLIHeadersExactly 是旧行为钉子:不带 Cookie 的 CLI 请求头,
// 转发给上游的头集合与改动前逐项一致(只剥逐跳头、占位鉴权、Host、Content-Length)。
func TestCopyForwardHeadersKeepsCLIHeadersExactly(t *testing.T) {
	source := http.Header{
		"Content-Type": {"application/json"}, "Accept": {"text/event-stream"},
		"Anthropic-Version": {"2023-06-01"}, "Anthropic-Beta": {"a", "b"},
		"User-Agent": {"claude-cli/2.0"}, "X-Stainless-Os": {"MacOS"},
		"Authorization": {"Bearer vibeone-relay"}, "X-Api-Key": {"vibeone-relay"},
		"Connection": {"keep-alive"}, "Content-Length": {"42"}, "Host": {"127.0.0.1:18081"},
	}
	want := http.Header{
		"Content-Type": {"application/json"}, "Accept": {"text/event-stream"},
		"Anthropic-Version": {"2023-06-01"}, "Anthropic-Beta": {"a", "b"},
		"User-Agent": {"claude-cli/2.0"}, "X-Stainless-Os": {"MacOS"},
	}
	got := make(http.Header)
	copyForwardHeaders(got, source)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CLI 头集合变了:\n got=%#v\nwant=%#v", got, want)
	}
}

func codexBinder(endpoint string) func(*testing.T, string) *Host {
	return func(t *testing.T, upstreamURL string) *Host { return bindCodexFixture(t, upstreamURL, endpoint) }
}

func TestRelayDoesNotForwardCookieUpstream(t *testing.T) {
	cases := []struct {
		name, path string
		bind       func(*testing.T, string) *Host
		webSocket  bool
	}{
		{name: "claude 直通", path: "/claude/v1/messages", bind: bindClaudeFixture},
		{name: "codex 直通", path: "/codex/v1/responses", bind: codexBinder("/v1/responses")},
		{name: "codex 转换", path: "/codex/v1/responses", bind: codexBinder("/v1/chat/completions")},
		{name: "claude WebSocket", path: "/claude/v1/messages", bind: bindClaudeFixture, webSocket: true},
		{name: "codex WebSocket", path: "/codex/v1/responses", bind: codexBinder("/v1/responses"), webSocket: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream, seen := newHeaderUpstream(t, `{"id":"x","choices":[]}`)
			host := tc.bind(t, upstream.URL)
			request := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{"model":"vibeone-main"}`))
			if tc.webSocket {
				request = httptest.NewRequest(http.MethodGet, tc.path, nil)
				request.Header.Set("Connection", "Upgrade")
				request.Header.Set("Upgrade", "websocket")
			}
			request.Header.Set("Cookie", "session=abc")
			request.Header.Set("X-Client-Trace", "keep")
			host.mux.ServeHTTP(httptest.NewRecorder(), request)
			got := seen.last(t)
			if got.Get("Cookie") != "" || got.Get("X-Client-Trace") != "keep" {
				t.Fatalf("上游不应收到 Cookie,其余头照常转发: %#v", got)
			}
		})
	}
}
