package bridge

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestFrontendErrorRedactsSecrets 钉住脱敏:前端错误文本里出现的 Key、令牌与 URL 查询参数不得原样进 app.log。
func TestFrontendErrorRedactsSecrets(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{"anthropic key", "request failed: sk-ant-api03-AbCdEf0123456789xyz rejected", "sk-ant-api03-AbCdEf0123456789xyz"},
		{"openai key", "invalid key sk-proj-ZZ99yy88xx77ww66", "sk-proj-ZZ99yy88xx77ww66"},
		{"bearer", "header Bearer abc.def-ghi_123 refused", "abc.def-ghi_123"},
		{"authorization header", `Authorization: Basic dXNlcjpwYXNz`, "dXNlcjpwYXNz"},
		{"x-api-key header", "x-api-key: plain-secret-value", "plain-secret-value"},
		{"json apiKey field", `payload {"apiKey":"shortsecret1","model":"m"}`, "shortsecret1"},
		{"json access token field", `{"accessToken": "tok_live_998877"}`, "tok_live_998877"},
		{"url query key", "GET https://generativelanguage.googleapis.com/v1/models?key=AIzaSyTESTKEY12&alt=json failed", "AIzaSyTESTKEY12"},
		{"route query token", "/models?token=routesecret42", "routesecret42"},
		{"jwt", "license eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl expired", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl"},
		{"long base64", "blob QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo0NTY3ODkw end", "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo0NTY3ODkw"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactFrontendSecrets(tc.input)
			if strings.Contains(got, tc.secret) {
				t.Fatalf("秘密未脱敏:\n输入 %q\n输出 %q", tc.input, got)
			}
			if !strings.Contains(got, frontendRedacted) && !strings.Contains(tc.input, "?") {
				t.Fatalf("应留下 %s 标记,实际 %q", frontendRedacted, got)
			}
		})
	}
}

// TestFrontendErrorKeepsOrdinaryText 钉住脱敏不误伤:普通报错、Vite 产物路径与 Vue 错误码链接原样保留。
func TestFrontendErrorKeepsOrdinaryText(t *testing.T) {
	for _, text := range []string{
		"Cannot read properties of undefined (reading 'models')",
		"setup@http://wails.localhost/assets/Models-DkY3a9fB.js:1:23456",
		"at renderComponentRoot (http://wails.localhost/assets/index-BX12abcd.js:2:3456)",
		"https://vuejs.org/error-reference/#runtime-1",
		"max_tokens: 4096",
		"/Users/someone/codes/vibeone/frontend/src/components/usage/UsageDashboardChart.vue",
	} {
		if got := redactFrontendSecrets(text); got != text {
			t.Fatalf("普通文本被改写:\n输入 %q\n输出 %q", text, got)
		}
	}
}

// TestFrontendErrorTruncatesFields 钉住限长:message ≤500 字节、stack 最多 20 帧且 ≤2KB,截断不切坏 UTF-8。
func TestFrontendErrorTruncatesFields(t *testing.T) {
	entry := sanitizeFrontendError(FrontendErrorReport{
		Kind:    "vue",
		Message: strings.Repeat("页面出错", 200),
		Stack:   strings.TrimSuffix(strings.Repeat("at frame (app.js:1:1)\n", 50), "\n"),
		Info:    strings.Repeat("i", 1000),
		Route:   "/usage?view=detail&token=abc",
	})
	if len(entry.message) > frontendMessageLimit || !utf8.ValidString(entry.message) {
		t.Fatalf("message 长度 %d 超限或切坏 UTF-8", len(entry.message))
	}
	if !strings.HasSuffix(entry.message, frontendEllipsis) {
		t.Fatalf("截断后应带省略号,实际结尾 %q", entry.message[len(entry.message)-6:])
	}
	if frames := strings.Count(entry.stack, "\n") + 1; frames != frontendStackFrames {
		t.Fatalf("stack 应只留 %d 帧,实际 %d", frontendStackFrames, frames)
	}
	if len(entry.info) > frontendFieldLimit {
		t.Fatalf("info 长度 %d 超限", len(entry.info))
	}
	if entry.route != "/usage" {
		t.Fatalf("route 应去掉查询串,实际 %q", entry.route)
	}

	long := sanitizeFrontendError(FrontendErrorReport{Stack: strings.Repeat("x", 10000)})
	if len(long.stack) > frontendStackLimit {
		t.Fatalf("stack 长度 %d 超过 %d", len(long.stack), frontendStackLimit)
	}
}

// TestFrontendErrorKindIsClosedSet 钉住 kind 闭集:前端传来的任意文本不会当作类别写进日志。
func TestFrontendErrorKindIsClosedSet(t *testing.T) {
	for kind, want := range map[string]string{
		"vue":                "vue",
		"error":              "error",
		"unhandledrejection": "unhandledrejection",
		"forged\nERROR x":    "unknown",
		"":                   "unknown",
	} {
		if got := sanitizeFrontendError(FrontendErrorReport{Kind: kind, Message: "m"}).kind; got != want {
			t.Fatalf("kind %q 应记为 %q,实际 %q", kind, want, got)
		}
	}
}
