package relay

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// pathUpstream 记下每次到达上游的 method、路径与注入的凭据。
type pathUpstream struct {
	mu       sync.Mutex
	arrivals []string
}

func newPathUpstream(t *testing.T) (*pathUpstream, string) {
	t.Helper()
	recorder := &pathUpstream{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credential := r.Header.Get("x-api-key")
		if credential == "" {
			credential = r.Header.Get("Authorization")
		}
		recorder.mu.Lock()
		recorder.arrivals = append(recorder.arrivals, r.Method+" "+r.URL.Path+" "+credential)
		recorder.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	return recorder, server.URL
}

func (recorder *pathUpstream) snapshot() []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return append([]string(nil), recorder.arrivals...)
}

// TestRelayUnknownPathsAreForwardedAsBefore 是「不拦截」钉子(在收口前的代码上同样通过):
// 清单外的子路径与 method 经监听入口照旧带真实凭据转发,响应原样回给客户端。
func TestRelayUnknownPathsAreForwardedAsBefore(t *testing.T) {
	cases := []struct {
		method, path, want string
		bind               func(*testing.T, string) *Host
	}{
		{http.MethodPost, "/claude/v1/foo", "POST /v1/foo sk-upstream", bindClaudeFixture},
		{http.MethodGet, "/claude/v1/models/claude-x", "GET /v1/models/claude-x sk-upstream", bindClaudeFixture},
		{http.MethodPost, "/codex/v1/responses/compact", "POST /v1/responses/compact Bearer sk-openai", codexBinder("/v1/responses")},
		{http.MethodGet, "/codex/v1/responses/resp_1", "GET /v1/responses/resp_1 Bearer sk-openai", codexBinder("/v1/responses")},
		{http.MethodDelete, "/codex/v1/files/file_1", "DELETE /v1/files/file_1 Bearer sk-openai", codexBinder("/v1/responses")},
	}
	for _, tc := range cases {
		upstream, upstreamURL := newPathUpstream(t)
		host := tc.bind(t, upstreamURL)
		request := cliRequest(tc.method, tc.path)
		recorder := httptest.NewRecorder()
		host.serverHandler(guardListenAddr).ServeHTTP(recorder, request)
		arrivals := upstream.snapshot()
		if recorder.Code != http.StatusOK || recorder.Body.String() != `{"ok":true}` ||
			len(arrivals) != 1 || arrivals[0] != tc.want {
			t.Errorf("%s %s: status=%d body=%q arrivals=%q, want %q",
				tc.method, tc.path, recorder.Code, recorder.Body.String(), arrivals, tc.want)
		}
	}
}

func newObservedCodexHost(t *testing.T) (*Host, *guardLogCapture, *captureRecorder) {
	t.Helper()
	_, upstreamURL := newPathUpstream(t)
	host := bindCodexFixture(t, upstreamURL, "/v1/responses")
	logs := &guardLogCapture{}
	host.pathLog = newPathObservations(logs.logf)
	return host, logs, withCapture(host)
}

// TestRelayLogsUnknownPathOncePerCombination:清单外路径每种(客户端, 类别, method+模板)组合
// 只记一行;不记 query、请求头与正文,ID 类段折叠;清单内路径不记。
func TestRelayLogsUnknownPathOncePerCombination(t *testing.T) {
	host, logs, _ := newObservedCodexHost(t)
	paths := []string{
		"/codex/v1/responses", "/codex/v1/responses/compact", "/codex/v1/responses/compact",
		"/codex/v1/responses/compact?token=secret-query", "/codex/v1/responses/resp_abc1", "/codex/v1/responses/resp_abc2",
	}
	for index, path := range paths {
		method := http.MethodPost
		if strings.Contains(path, "resp_abc") {
			method = http.MethodGet
		}
		request := httptest.NewRequest(method, path, strings.NewReader(`{"model":"vibeone-main","input":"secret-body"}`))
		request.Header.Set("Authorization", "Bearer vibeone-relay")
		request.Header.Set("X-Probe", fmt.Sprintf("secret-header-%d", index))
		host.mux.ServeHTTP(httptest.NewRecorder(), request)
	}
	lines := logs.snapshot()
	want := []string{
		"client=codex kind=other request=POST /v1/responses/compact",
		"client=codex kind=other request=GET /v1/responses/{id}",
	}
	if len(lines) != len(want) || !strings.Contains(lines[0], want[0]) || !strings.Contains(lines[1], want[1]) {
		t.Fatalf("每种组合只记一行:\n got=%q\nwant=%q", lines, want)
	}
	joined := strings.Join(lines, "\n")
	for _, leaked := range []string{"secret-query", "secret-body", "secret-header", "resp_abc", "vibeone-relay", "sk-openai"} {
		if strings.Contains(joined, leaked) {
			t.Fatalf("观察日志不应包含 %q: %q", leaked, lines)
		}
	}
}

// TestRelayUnknownPathLogSkipsGuardRejections:入口拦截开启时被拒绝的请求不进统计(与活跃度同口径)。
func TestRelayUnknownPathLogSkipsGuardRejections(t *testing.T) {
	host, logs, _ := newObservedCodexHost(t)
	host.crossSiteBlockingOverride = true
	request := cliRequest(http.MethodPost, "/codex/v1/responses/compact")
	request.Header.Set("Origin", "https://evil.example")
	recorder := httptest.NewRecorder()
	host.serverHandler(guardListenAddr).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || len(logs.snapshot()) != 0 {
		t.Fatalf("被拒绝的请求不应计入清单外路径: status=%d logs=%q", recorder.Code, logs.snapshot())
	}
}

func TestRelayUnknownPathLogIsBounded(t *testing.T) {
	logs := &guardLogCapture{}
	observations := newPathObservations(logs.logf)
	for index := 0; index < maxPathObservations+10; index++ {
		segment := fmt.Sprintf("%c%c", 'a'+index/26, 'a'+index%26)
		observations.observe(relayManagedPath(http.MethodPost, "/codex/v1/"+segment, false))
	}
	lines := logs.snapshot()
	if len(lines) != maxPathObservations+1 || !strings.Contains(lines[len(lines)-1], "上限") {
		t.Fatalf("组合数到上限后只再记一行提示: got %d lines, last=%q", len(lines), lines[len(lines)-1])
	}
}

// TestRelaySummaryMarksOnlyUnknownPaths:诊断摘要只给清单外请求带 unknownPath 标签;
// 清单内请求的摘要 JSON 不出现这个键(requests.log 行与改动前同形)。
func TestRelaySummaryMarksOnlyUnknownPaths(t *testing.T) {
	host, _, diag := newObservedCodexHost(t)
	for _, path := range []string{"/codex/v1/responses", "/codex/v1/responses/compact?x=1"} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"vibeone-main"}`))
		host.mux.ServeHTTP(httptest.NewRecorder(), request)
	}
	diag.mu.Lock()
	defer diag.mu.Unlock()
	if len(diag.items) != 2 {
		t.Fatalf("每个请求一条摘要: %#v", diag.items)
	}
	known, unknown := diag.items[0], diag.items[1]
	encoded, _ := json.Marshal(known)
	if known.UnknownPath != "" || strings.Contains(string(encoded), "unknownPath") {
		t.Fatalf("清单内请求不带 unknownPath: %s", encoded)
	}
	if unknown.UnknownPath != "POST /v1/responses/compact" {
		t.Fatalf("清单外请求的标签 = %q", unknown.UnknownPath)
	}
}
