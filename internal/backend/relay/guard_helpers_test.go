package relay

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// guardListenAddr 是测试里 serverHandler 的监听地址:默认配置的回环端口。
const guardListenAddr = "127.0.0.1:18081"

// guardLogCapture 同步收下入口观察日志。
type guardLogCapture struct {
	mu    sync.Mutex
	lines []string
}

func (capture *guardLogCapture) logf(format string, args ...any) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	capture.lines = append(capture.lines, fmt.Sprintf(format, args...))
}

func (capture *guardLogCapture) snapshot() []string {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return append([]string(nil), capture.lines...)
}

// guardHarness 是对 serverHandler 的测试夹具:上游命中计数、摘要捕获与日志捕获。
type guardHarness struct {
	host    *Host
	handler http.Handler
	hits    *atomic.Int32
	diag    *captureRecorder
	logs    *guardLogCapture
}

type guardOptions struct {
	block      bool
	listenAddr string
	bind       func(*testing.T, string) *Host
}

func newGuardHarness(t *testing.T, options guardOptions) *guardHarness {
	t.Helper()
	hits := &atomic.Int32{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream", "yes")
		if isWebSocketUpgrade(r) {
			w.WriteHeader(http.StatusBadRequest)
		}
		_, _ = w.Write([]byte(`{"id":"msg_1","object":"response"}`))
	}))
	t.Cleanup(upstream.Close)
	if options.bind == nil {
		options.bind = bindClaudeFixture
	}
	if options.listenAddr == "" {
		options.listenAddr = guardListenAddr
	}
	host := options.bind(t, upstream.URL)
	host.crossSiteBlockingOverride = options.block
	logs := &guardLogCapture{}
	host.guardLog = newGuardObservations(logs.logf)
	diag := withCapture(host)
	return &guardHarness{host: host, handler: host.serverHandler(options.listenAddr), hits: hits, diag: diag, logs: logs}
}

func (harness *guardHarness) serve(request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	harness.handler.ServeHTTP(recorder, request)
	return recorder
}

// cliRequest 构造 CLI 形状的请求:Host 为回环、无 Origin、无 Sec-Fetch-*、JSON 正文。
func cliRequest(method, path string) *http.Request {
	request := httptest.NewRequest(method, "http://"+guardListenAddr+path,
		strings.NewReader(`{"model":"vibeone-main","max_tokens":1,"messages":[]}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "claude-cli/2.0.0 (external, cli)")
	request.Header.Set("Authorization", "Bearer vibeone-relay")
	return request
}

func webSocketRequest(path string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "http://"+guardListenAddr+path, nil)
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	request.Header.Set("Sec-WebSocket-Version", "13")
	return request
}

type guardCase struct {
	name   string
	mutate func(*http.Request)
	block  bool
}

func setHeader(key, value string) func(*http.Request) {
	return func(request *http.Request) { request.Header.Set(key, value) }
}

func setHost(value string) func(*http.Request) {
	return func(request *http.Request) { request.Host = value }
}

// guardRuleCases 覆盖规则 a 到 e 的命中与放行边界;block 是拦截开启时的期望。
func guardRuleCases() []guardCase {
	return []guardCase{
		{"a OPTIONS 预检", func(request *http.Request) { request.Method = http.MethodOptions }, true},
		{"b Sec-Fetch-Site cross-site", setHeader("Sec-Fetch-Site", "cross-site"), true},
		{"b Sec-Fetch-Site same-site", setHeader("Sec-Fetch-Site", "same-site"), true},
		{"b Sec-Fetch-Site none 放行", setHeader("Sec-Fetch-Site", "none"), false},
		{"b Sec-Fetch-Site same-origin 放行", setHeader("Sec-Fetch-Site", "same-origin"), false},
		{"c Origin https", setHeader("Origin", "https://evil.example"), true},
		{"c Origin http localhost", setHeader("Origin", "http://localhost:3000"), true},
		{"c Origin null", setHeader("Origin", "null"), true},
		{"c Origin app 放行", setHeader("Origin", "app://claude"), false},
		{"c Origin vscode-webview 放行", setHeader("Origin", "vscode-webview://abc"), false},
		{"c Origin file 放行", setHeader("Origin", "file://"), false},
		{"d text/plain", setHeader("Content-Type", "Text/Plain;charset=UTF-8"), true},
		{"d 表单", setHeader("Content-Type", "application/x-www-form-urlencoded"), true},
		{"d multipart 只观察", setHeader("Content-Type", "multipart/form-data; boundary=x"), false},
		{"d 缺省 Content-Type 放行", func(request *http.Request) { request.Header.Del("Content-Type") }, false},
		{"e Host 非回环", setHost("evil.example:18081"), true},
		{"e Host localhost 放行", setHost("localhost:18081"), false},
		{"e Host 127.0.0.2 放行", setHost("127.0.0.2:18081"), false},
		{"e Host ::1 放行", setHost("[::1]:18081"), false},
		{"e 空 Host 放行", setHost(""), false},
	}
}
