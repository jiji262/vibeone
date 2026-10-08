package relay

import (
	"net/http"
	"strings"
	"testing"
)

type knownPathCase struct {
	method, path string
	websocket    bool
	known        bool
}

// TestRelayManagedPathKnownList:清单按 method + 子路径(+是否 WebSocket)精确判定,
// 近似路径(换 method、尾斜杠、少 /v1、子资源)一律算清单外。
func TestRelayManagedPathKnownList(t *testing.T) {
	cases := []knownPathCase{
		{http.MethodPost, "/claude/v1/messages", false, true},
		{http.MethodPost, "/claude/v1/messages/count_tokens", false, true},
		{http.MethodGet, "/claude/v1/models", false, true},
		{http.MethodPost, "/codex/v1/responses", false, true},
		{http.MethodPost, "/codex/v1/chat/completions", false, true},
		{http.MethodGet, "/codex/v1/models", false, true},
		{http.MethodGet, "/codex/v1/responses", true, true},
		{http.MethodGet, "/claude/v1/messages", false, false},
		{http.MethodPost, "/claude/v1/messages/", false, false},
		{http.MethodHead, "/claude/v1/models", false, false},
		{http.MethodGet, "/claude/v1/models/claude-opus-5", false, false},
		{http.MethodGet, "/claude/v1/messages", true, false},
		{http.MethodGet, "/codex/v1/responses", false, false},
		{http.MethodPost, "/codex/responses", false, false},
		{http.MethodPost, "/codex/v1/responses/compact", false, false},
		{http.MethodGet, "/codex/v1/models", true, false},
		{http.MethodPost, "/claude/v1/responses", false, false},
		{http.MethodPost, "/codex/v1/messages", false, false},
	}
	for _, tc := range cases {
		if got := relayManagedPath(tc.method, tc.path, tc.websocket); got.known != tc.known {
			t.Errorf("%s %s websocket=%t: known=%t, want %t", tc.method, tc.path, tc.websocket, got.known, tc.known)
		}
	}
}

// TestRelayPathTemplateFoldsIDs:路径模板只保留版本段与小写词,其余段(含数字、大写、
// 点号、非 ASCII、控制字符或过长)折叠成 {id};段数有上限。
func TestRelayPathTemplateFoldsIDs(t *testing.T) {
	cases := map[string]string{
		"/v1/responses/compact":          "/v1/responses/compact",
		"/api/event_logging/batch":       "/api/event_logging/batch",
		"/v1/responses/resp_abc123":      "/v1/responses/{id}",
		"/v1/models/claude-opus-5":       "/v1/models/{id}",
		"/v1/models/gpt-5.6-sol":         "/v1/models/{id}",
		"/v1/files/sk-ant-api03-SECRET":  "/v1/files/{id}",
		"/v1/" + strings.Repeat("a", 33): "/v1/{id}",
		"/v1/" + strings.Repeat("a", 32): "/v1/" + strings.Repeat("a", 32),
		"/v1/Upper":                      "/v1/{id}",
		"/v1/模型":                         "/v1/{id}",
		"/v1/a\nb":                       "/v1/{id}",
		"/v1/messages/":                  "/v1/messages/",
		"/v12/x":                         "/v12/x",
		"/v/x":                           "/v/x",
		"/":                              "/",
		"/a/b/c/d/e/f/g/h/i/j":           "/a/b/c/d/e/f/g/h/{more}",
		"/1/2/3/4/5/6/7/8":               "/{id}/{id}/{id}/{id}/{id}/{id}/{id}/{id}",
		"/" + strings.Repeat("x/", 1000): "/x/x/x/x/x/x/x/x/{more}",
	}
	for rest, want := range cases {
		if got := pathTemplate(rest); got != want {
			t.Errorf("pathTemplate(%q) = %q, want %q", rest, got, want)
		}
	}
}

// TestRelayPathUnknownLabel:只有客户端路由下的清单外请求有标签「METHOD 路径模板」。
func TestRelayPathUnknownLabel(t *testing.T) {
	cases := []struct {
		method, path string
		websocket    bool
		want         string
	}{
		{http.MethodPost, "/claude/v1/messages", false, ""},
		{http.MethodGet, "/codex/v1/responses", true, ""},
		{http.MethodPost, "/codex/v1/responses/compact", false, "POST /v1/responses/compact"},
		{http.MethodGet, "/codex/v1/responses/resp_123", false, "GET /v1/responses/{id}"},
		{http.MethodGet, "/codex/v1/realtime", true, "WEBSOCKET /v1/realtime"},
		{"PROPFIND", "/claude/v1/messages", false, "other /v1/messages"},
		{http.MethodPost, "/healthz", false, ""},
		{http.MethodPost, "/v1/messages", false, ""},
	}
	for _, tc := range cases {
		if got := relayManagedPath(tc.method, tc.path, tc.websocket).unknownLabel(); got != tc.want {
			t.Errorf("%s %s websocket=%t: label=%q, want %q", tc.method, tc.path, tc.websocket, got, tc.want)
		}
	}
}
