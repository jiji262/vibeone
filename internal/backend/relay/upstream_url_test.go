package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// upstreamURLCase 是中继上游地址拼接的一行样本。
type upstreamURLCase struct {
	name     string
	base     string
	rest     string
	rawQuery string
	want     string
}

// 钉子测试:base 不以版本段结尾时,Claude 透传与补全路径的上游地址与改动前逐字节一致。
func TestClaudeUpstreamURLKeepsUnversionedBases(t *testing.T) {
	cases := []upstreamURLCase{
		{name: "官方根地址透传", base: "https://api.anthropic.com", rest: "/v1/models", want: "https://api.anthropic.com/v1/models"},
		{name: "尾斜杠透传", base: "https://api.anthropic.com/", rest: "/v1/models", want: "https://api.anthropic.com/v1/models"},
		{name: "带前缀透传", base: "https://open.bigmodel.cn/api/anthropic", rest: "/v1/models", want: "https://open.bigmodel.cn/api/anthropic/v1/models"},
		{name: "非版本子路径", base: "https://api.anthropic.com", rest: "/api/event_logging/batch", want: "https://api.anthropic.com/api/event_logging/batch"},
		{name: "带查询串", base: "https://api.anthropic.com", rest: "/v1/models", rawQuery: "limit=5", want: "https://api.anthropic.com/v1/models?limit=5"},
		{name: "messages", base: "https://api.anthropic.com", rest: "/v1/messages", want: "https://api.anthropic.com/v1/messages"},
		{name: "count_tokens", base: "https://aihubmix.com/v1", rest: "/v1/messages/count_tokens", want: "https://aihubmix.com/v1/messages/count_tokens"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeUpstreamURL(tc.base, tc.rest, tc.rawQuery); got != tc.want {
				t.Fatalf("claudeUpstreamURL(%q, %q) = %q, want %q", tc.base, tc.rest, got, tc.want)
			}
		})
	}
}

// 钉子测试:base 不以版本段结尾时,Codex 透传地址不变;补全路径继续走 OpenAIEndpointURL。
func TestCodexUpstreamURLKeepsUnversionedBases(t *testing.T) {
	cases := []struct {
		upstreamURLCase
		shape, endpoint string
	}{
		{upstreamURLCase: upstreamURLCase{name: "根地址透传", base: "https://api.openai.com", rest: "/v1/models", want: "https://api.openai.com/v1/models"}},
		{upstreamURLCase: upstreamURLCase{name: "尾斜杠透传", base: "https://proxy.test/openai/", rest: "/v1/models", want: "https://proxy.test/openai/v1/models"}},
		{upstreamURLCase: upstreamURLCase{name: "带查询串", base: "https://api.openai.com", rest: "/v1/models", rawQuery: "client_version=1", want: "https://api.openai.com/v1/models?client_version=1"}},
		{upstreamURLCase: upstreamURLCase{name: "大写 /V1 不当版本段", base: "https://proxy.test/V1", rest: "/v1/models", want: "https://proxy.test/V1/v1/models"}},
		{upstreamURLCase: upstreamURLCase{name: "补全路径", base: "https://api.openai.com/v1", rest: "/v1/responses", want: "https://api.openai.com/v1/responses"},
			shape: "/v1/responses", endpoint: "/v1/responses"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := codexUpstreamURL(codexUpstreamRoute{baseURL: tc.base, endpoint: tc.endpoint, rest: tc.rest, rawQuery: tc.rawQuery, shape: tc.shape})
			if got != tc.want {
				t.Fatalf("codexUpstreamURL(%q, %q) = %q, want %q", tc.base, tc.rest, got, tc.want)
			}
		})
	}
}

// base 以版本段结尾时,非补全透传路径不再拼出 /v1/v1。
func TestUpstreamURLDedupesVersionedBase(t *testing.T) {
	if got := claudeUpstreamURL("https://aihubmix.com/v1", "/v1/models", "limit=5"); got != "https://aihubmix.com/v1/models?limit=5" {
		t.Fatalf("claudeUpstreamURL = %q", got)
	}
	got := codexUpstreamURL(codexUpstreamRoute{baseURL: "https://open.bigmodel.cn/api/paas/v4", rest: "/v1/models"})
	if got != "https://open.bigmodel.cn/api/paas/v4/models" {
		t.Fatalf("codexUpstreamURL = %q", got)
	}
}

// 端到端:BaseURL 带 /v1 的渠道,经中继请求 /v1/models 时上游收到的路径只有一个 /v1。
func TestPassthroughWithVersionedBaseHitsSingleVersion(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer upstream.Close()

	hosts := map[string]*Host{
		"/claude/v1/models": bindClaudeFixture(t, upstream.URL+"/v1"),
		"/codex/v1/models":  bindCodexFixture(t, upstream.URL+"/v1", "/v1/responses"),
	}
	for path, host := range hosts {
		gotPath = ""
		recorder := httptest.NewRecorder()
		host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK || gotPath != "/v1/models" {
			t.Fatalf("%s: status=%d 上游路径=%q body=%s", path, recorder.Code, gotPath, recorder.Body.String())
		}
	}
}
