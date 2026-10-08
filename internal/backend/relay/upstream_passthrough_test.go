package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	modeladapter "cursor/internal/backend/agent/model"
)

// fixedUpstreamResponse 是假上游逐字节固定的响应(含固定 Date,便于整头比对)。
type fixedUpstreamResponse struct {
	status  int
	headers map[string]string
	body    string
}

func fixedUpstream(t *testing.T, response fixedUpstreamResponse) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for key, value := range response.headers {
			w.Header().Set(key, value)
		}
		w.Header().Set("Date", "Wed, 07 Oct 2026 00:00:00 GMT")
		w.WriteHeader(response.status)
		_, _ = io.WriteString(w, response.body)
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

// directUpstreamReference 绕过 relay 直接请求假上游,得到客户端本应看到的原样响应。
func directUpstreamReference(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	response, err := client.Post(url, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("direct upstream: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read upstream: %v", err)
	}
	return response, body
}

// TestUpstreamErrorPassthroughIsByteIdentical 是旧行为钉子:直通路径上游返回的状态码、
// 全部响应头与正文逐字节原样到达客户端,且不带任何 X-VibeOne-* 标记(正常 200 同样)。
func TestUpstreamErrorPassthroughIsByteIdentical(t *testing.T) {
	responses := []fixedUpstreamResponse{
		{http.StatusOK, map[string]string{"Content-Type": "application/json", "Request-Id": "req_ok"}, `{"id":"msg_1"}`},
		{http.StatusTooManyRequests, map[string]string{"Content-Type": "application/json", "Retry-After": "7",
			"X-Ratelimit-Remaining-Requests": "0", "X-Custom": "a"}, `{"error":{"type":"rate_limit_error","message":"slow down"}}`},
		{http.StatusBadGateway, map[string]string{"Content-Type": "text/plain"}, "upstream gateway broke"},
		{http.StatusBadRequest, map[string]string{"Content-Type": "application/json"}, `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`},
	}
	clients := []struct {
		path string
		bind func(t *testing.T, url string) *Host
	}{
		{"/claude/v1/messages", bindClaudeFixture},
		{"/codex/v1/responses", func(t *testing.T, url string) *Host { return bindCodexFixture(t, url, "/v1/responses") }},
	}
	for _, client := range clients {
		for _, fixed := range responses {
			upstream := fixedUpstream(t, fixed)
			reference, referenceBody := directUpstreamReference(t, upstream.URL)
			recorder := serveRelay(client.bind(t, upstream.URL), postRelay(client.path, strings.NewReader(`{"model":"vibeone-main"}`)))
			if recorder.Code != reference.StatusCode || !bytes.Equal(recorder.Body.Bytes(), referenceBody) {
				t.Fatalf("%s %d: 状态码或正文被改动: %d %q", client.path, fixed.status, recorder.Code, recorder.Body.String())
			}
			if !reflect.DeepEqual(recorder.Header(), reference.Header) {
				t.Fatalf("%s %d: 响应头被改动:\n got=%v\nwant=%v", client.path, fixed.status, recorder.Header(), reference.Header)
			}
		}
	}
}

// TestLocalCodex429AnnotatedHasNoVibeOneOrigin:本机 Codex 429/400 是上游错误,
// 只带与直连路径同源的中文注释,不加「VibeOne：」前缀与任何 X-VibeOne-* 头,字节与改造前一致。
func TestLocalCodex429AnnotatedHasNoVibeOneOrigin(t *testing.T) {
	cases := []fixedUpstreamResponse{
		{http.StatusTooManyRequests, map[string]string{"Content-Type": "application/json"}, `{"retry_after":120}`},
		{http.StatusBadRequest, map[string]string{"Content-Type": "application/json"}, `{"detail":"internal error"}`},
	}
	for _, fixed := range cases {
		loginLocalCodexFixture(t)
		upstream := fixedUpstream(t, fixed)
		host := bindLocalCodexFixture(t, upstream.URL)
		recorder := serveRelay(host, postRelay("/codex/responses", strings.NewReader(`{"model":"vibeone-main","input":[]}`)))
		annotated := modeladapter.BuildLocalCodexUpstreamError(fixed.status, []byte(fixed.body)).Error()
		var want bytes.Buffer
		_ = json.NewEncoder(&want).Encode(map[string]any{"error": map[string]any{"type": "api_error", "message": annotated}})
		if recorder.Code != fixed.status || recorder.Body.String() != want.String() {
			t.Fatalf("%d: 注释后的上游错误应与改造前逐字节一致:\n got=%q\nwant=%q", fixed.status, recorder.Body.String(), want.String())
		}
		wantHeader := http.Header{"Content-Type": {"application/json"}}
		if !reflect.DeepEqual(recorder.Header(), wantHeader) {
			t.Fatalf("%d: 不得追加任何响应头: %v", fixed.status, recorder.Header())
		}
	}
}
