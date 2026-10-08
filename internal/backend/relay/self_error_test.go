package relay

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cursor/internal/codexauth"
)

// selfErrorExpect 描述一条 VibeOne 自造错误在客户端看到的样子。
type selfErrorExpect struct {
	status int
	class  string
	shape  string // anthropic | openai
	detail string // 改造前 message 里的原文片段,必须保留
}

type relayErrorPayload struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeRelayError(t *testing.T, recorder *httptest.ResponseRecorder) relayErrorPayload {
	t.Helper()
	var payload relayErrorPayload
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("错误体应为 JSON: %v body=%s", err, recorder.Body.String())
	}
	return payload
}

func assertSelfError(t *testing.T, recorder *httptest.ResponseRecorder, want selfErrorExpect) {
	t.Helper()
	if recorder.Code != want.status {
		t.Fatalf("状态码应保持 %d,得到 %d body=%s", want.status, recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("X-VibeOne-Error-Origin"); got != "vibeone" {
		t.Fatalf("X-VibeOne-Error-Origin = %q, want vibeone", got)
	}
	if got := recorder.Header().Get("X-VibeOne-Error-Class"); got != want.class {
		t.Fatalf("X-VibeOne-Error-Class = %q, want %q", got, want.class)
	}
	payload := decodeRelayError(t, recorder)
	if want.shape == "anthropic" && payload.Type != "error" {
		t.Fatalf("应保持 Anthropic 错误结构: %s", recorder.Body.String())
	}
	if want.shape == "openai" && payload.Type != "" {
		t.Fatalf("应保持 OpenAI 错误结构: %s", recorder.Body.String())
	}
	if payload.Error.Type != "api_error" {
		t.Fatalf("error.type 必须保持 api_error,得到 %q", payload.Error.Type)
	}
	if !strings.HasPrefix(payload.Error.Message, "VibeOne：") {
		t.Fatalf("自造错误 message 应以「VibeOne：」开头: %q", payload.Error.Message)
	}
	if !strings.Contains(payload.Error.Message, want.detail) {
		t.Fatalf("message 必须保留原文 %q: %q", want.detail, payload.Error.Message)
	}
}

// closedUpstreamURL 返回一个刚关闭、必然拒连的本机地址。
func closedUpstreamURL(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	return "http://" + addr
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("client body broken") }

type zeroReader struct{}

func (zeroReader) Read(buffer []byte) (int, error) {
	clear(buffer)
	return len(buffer), nil
}

func oversizedBody() io.Reader {
	return io.LimitReader(zeroReader{}, maxRelayBodyBytes+1)
}

func serveRelay(host *Host, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	return recorder
}

func postRelay(path string, body io.Reader) *http.Request {
	return httptest.NewRequest(http.MethodPost, path, body)
}

func webSocketRelayRequest(path string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	return request
}

func TestSelfErrorsKeepStatusAndTypeAddOriginHeaders(t *testing.T) {
	cases := []struct {
		name    string
		host    func(t *testing.T) *Host
		request requestFactory
		want    selfErrorExpect
	}{
		{"claude 未接管", unboundHost, jsonPost("/claude/v1/messages", `{"model":"vibeone-sonnet"}`),
			selfErrorExpect{http.StatusServiceUnavailable, "route_missing", "anthropic", "未启用接管"}},
		{"claude 读请求体失败", unboundHost, readerPost("/claude/v1/messages", func() io.Reader { return failingBody{} }),
			selfErrorExpect{http.StatusBadRequest, "request_invalid", "anthropic", "读取请求体失败: client body broken"}},
		{"claude 请求体过大", unboundHost, readerPost("/claude/v1/messages", oversizedBody),
			selfErrorExpect{http.StatusRequestEntityTooLarge, "body_too_large", "anthropic", "请求体超过 64MB 上限"}},
		{"claude 连不上上游", closedClaudeHost, jsonPost("/claude/v1/messages", `{"model":"vibeone-sonnet","messages":[]}`),
			selfErrorExpect{http.StatusBadGateway, "connect_failed", "anthropic", "请求上游失败: "}},
		{"claude WebSocket 未接管", unboundHost, webSocketGet("/claude/v1/messages"),
			selfErrorExpect{http.StatusServiceUnavailable, "route_missing", "anthropic", "未启用接管"}},
		{"codex 未接管", unboundHost, jsonPost("/codex/v1/responses", `{"model":"vibeone-main"}`),
			selfErrorExpect{http.StatusServiceUnavailable, "route_missing", "openai", "未启用接管"}},
		{"codex 请求体过大", unboundHost, readerPost("/codex/v1/responses", oversizedBody),
			selfErrorExpect{http.StatusRequestEntityTooLarge, "body_too_large", "openai", "请求体超过 64MB 上限"}},
		{"codex 反向形态", codexHost("https://example.invalid", "/v1/responses"),
			jsonPost("/codex/v1/chat/completions", `{"model":"vibeone-main","messages":[]}`),
			selfErrorExpect{http.StatusServiceUnavailable, "request_rejected", "openai", "反向转换暂不支持"}},
		{"codex 转换要求 JSON", codexHost("https://example.invalid", "/v1/chat/completions"),
			jsonPost("/codex/v1/responses", `not json`),
			selfErrorExpect{http.StatusBadRequest, "convert_failed", "openai", "responses→chat 转换要求请求体为 JSON"}},
		{"codex 转换路径连不上上游", closedCodexChatHost, jsonPost("/codex/v1/responses", `{"model":"vibeone-main","input":"hi"}`),
			selfErrorExpect{http.StatusBadGateway, "connect_failed", "openai", "请求上游失败: "}},
		{"codex 转换路径上游回非 JSON", nonJSONChatHost, jsonPost("/codex/v1/responses", `{"model":"vibeone-main","input":"hi"}`),
			selfErrorExpect{http.StatusBadGateway, "convert_failed", "openai", "上游响应不是合法 JSON"}},
		{"codex WebSocket 形态转换", codexHost("https://example.invalid", "/v1/responses"),
			webSocketGet("/codex/v1/chat/completions"),
			selfErrorExpect{http.StatusServiceUnavailable, "request_rejected", "openai", "WebSocket 路径不支持端点形态转换"}},
		{"本机 Codex chat 形态", loggedInLocalCodexHost, jsonPost("/codex/chat/completions", `{"model":"vibeone-main","messages":[]}`),
			selfErrorExpect{http.StatusServiceUnavailable, "request_rejected", "openai", "仅支持 responses 形态请求"}},
		{"本机 Codex 未登录", loggedOutLocalCodexHost, jsonPost("/codex/responses", `{"model":"vibeone-main","input":[]}`),
			selfErrorExpect{http.StatusServiceUnavailable, "auth_invalid", "openai", "本机 Codex 登录态不可用，请先运行 codex login"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := tc.host(t)
			assertSelfError(t, serveRelay(host, tc.request(t)), tc.want)
		})
	}
}

// TestSelfErrorMessageNamesClassThenKeepsDetail 钉住 message 的完整格式:前缀 + 分类人话 +(原文)。
func TestSelfErrorMessageNamesClassThenKeepsDetail(t *testing.T) {
	host := unboundHost(t)
	recorder := serveRelay(host, postRelay("/claude/v1/messages", strings.NewReader(`{"model":"vibeone-sonnet"}`)))
	want := "VibeOne：未接管或渠道不可用（客户端 claude-code 未启用接管）"
	if got := decodeRelayError(t, recorder).Error.Message; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

type requestFactory func(*testing.T) *http.Request

func jsonPost(path string, body string) requestFactory {
	return func(*testing.T) *http.Request { return postRelay(path, strings.NewReader(body)) }
}

func readerPost(path string, body func() io.Reader) requestFactory {
	return func(*testing.T) *http.Request { return postRelay(path, body()) }
}

func webSocketGet(path string) requestFactory {
	return func(*testing.T) *http.Request { return webSocketRelayRequest(path) }
}

func codexHost(upstreamURL string, endpoint string) func(*testing.T) *Host {
	return func(t *testing.T) *Host { return bindCodexFixture(t, upstreamURL, endpoint) }
}

func closedClaudeHost(t *testing.T) *Host {
	return bindClaudeFixture(t, closedUpstreamURL(t))
}

func closedCodexChatHost(t *testing.T) *Host {
	return bindCodexFixture(t, closedUpstreamURL(t), "/v1/chat/completions")
}

func unboundHost(t *testing.T) *Host {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	return host
}

func nonJSONChatHost(t *testing.T) *Host {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`not json`))
	}))
	t.Cleanup(upstream.Close)
	return bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
}

func loggedInLocalCodexHost(t *testing.T) *Host {
	loginLocalCodexFixture(t)
	return bindLocalCodexFixture(t, "http://127.0.0.1:0")
}

func loggedOutLocalCodexHost(t *testing.T) *Host {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()
	return bindLocalCodexFixture(t, "http://127.0.0.1:0")
}
