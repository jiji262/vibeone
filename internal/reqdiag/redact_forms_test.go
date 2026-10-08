package reqdiag

import (
	"strings"
	"testing"
)

// assertScrubbed 逐条比对 Scrub 的输出(不截断,只看规则本身)。
func assertScrubbed(t *testing.T, redactor *Redactor, cases map[string]string) {
	t.Helper()
	for input, want := range cases {
		if got := redactor.Scrub(input); got != want {
			t.Errorf("Scrub(%q)\n got %q\nwant %q", input, got, want)
		}
	}
}

// api key 的名字写法很多:下划线、不带分隔、环境变量、JSON 字段、不带 scheme 的 query 参数;取值不一定带 sk- 前缀。
// query 写法的取值止于 &,后面的普通参数原样保留。
func TestRedactorRemovesAPIKeyNameVariants(t *testing.T) {
	assertScrubbed(t, NewRedactor(), map[string]string{
		"api_key=uscore-token-0123 rejected":                         "api_key=[REDACTED] rejected",
		"apikey: nosep-token-0123":                                   "apikey: [REDACTED]",
		"OPENAI_API_KEY=env-token-0123 is set":                       "OPENAI_API_KEY=[REDACTED] is set",
		`{"apiKey":"json-token-0123","model":"gpt-5"}`:               `{"apiKey":"[REDACTED]","model":"gpt-5"}`,
		"GET /v1/models?api_key=query-token-0123&model=gpt-5 HTTP/1": "GET /v1/models?api_key=[REDACTED]&model=gpt-5 HTTP/1",
	})
}

// 头取值里带反斜杠时不能只遮到反斜杠为止,否则后半段原样漏出;转义的收尾引号(\")仍保留。
func TestRedactorAPIKeyValueSpansBackslash(t *testing.T) {
	assertScrubbed(t, NewRedactor(), map[string]string{
		`x-api-key: head\tail-token-0123 rejected`: "x-api-key: [REDACTED] rejected",
		`{\"x-api-key\":\"head\\tail-0123\"}`:      `{\"x-api-key\":\"[REDACTED]\"}`,
	})
}

// URL 里的凭据不只在 http(s) 的 query:userinfo(user:password@)、ws/wss 的 query、
// JSON 转义斜杠(https:\/\/)写出来的 URL 同样要去掉;& 转义成的 \u0026 不能让 query 提前收尾。
func TestRedactorRemovesURLCredentialForms(t *testing.T) {
	assertScrubbed(t, NewRedactor(), map[string]string{
		"proxy http://alice:userinfo-pw-0123@proxy.local:8080 refused": "proxy http://[REDACTED]@proxy.local:8080 refused",
		`Get "https://alice:p@ss-0123@api.example.com/v1": EOF`:        `Get "https://[REDACTED]@api.example.com/v1": EOF`,
		`dial "wss://api.example.com/v1/responses?token=ws-0123": bad`: `dial "wss://api.example.com/v1/responses": bad`,
		"GET WSS://API.EXAMPLE.COM/v1?token=upper-0123 failed":         "GET WSS://API.EXAMPLE.COM/v1 failed",
		`{\"url\":\"https:\/\/api.example.com\/v1\/m?key=esc-0123\"}`:  `{\"url\":\"https:\/\/api.example.com\/v1\/m\"}`,
		`{\"url\":\"https:\/\/bob:esc-pw-0123@api.example.com\/v1\"}`:  `{\"url\":\"https:\/\/[REDACTED]@api.example.com\/v1\"}`,
		`https:\/\/api.example.com\/v1?model=x\u0026key=amp-0123 end`:  `https:\/\/api.example.com\/v1 end`,
	})
}

// Authorization 的另外两种写法:Basic 凭据(base64 的 user:password)与 Bearer 后不带空格直接跟冒号。
func TestRedactorRemovesAuthorizationVariants(t *testing.T) {
	assertScrubbed(t, NewRedactor(), map[string]string{
		"Authorization: Basic YWxpY2U6YmFzaWMtcHctMDEyMw== rejected": "Authorization: Basic [REDACTED] rejected",
		"proxy-authorization: basic Ym9iOnMzY3JldC0wMTIz":            "proxy-authorization: basic [REDACTED]",
		"Authorization: Bearer:colon-token-0123 rejected":            "Authorization: Bearer [REDACTED] rejected",
	})
}

// 只有部分脱敏器认得的秘密(诊断信息才知道的 OTel 令牌、授权凭据、Cursor 令牌)可能先被截断:
// 外来字段在记录时截到 256 字、app.log 失败行截到 200 字,秘密只剩省略号前的一段前缀,精确替换对不上。
func TestRedactorRemovesKnownSecretPrefixAtCut(t *testing.T) {
	const secret = "cursor-access-HOTEL-1122"
	padding := strings.Repeat("a", maxErrorRunes-10) + " "
	cut := TruncateRunes(padding+secret+" tail", maxErrorRunes)
	if leftover := secret[:maxErrorRunes-len(padding)]; cut != padding+leftover+ellipsis {
		t.Fatalf("夹具应让截断处留下秘密前缀 %q: %q", leftover, cut[len(padding):])
	}
	if got := NewRedactor(secret).Scrub(cut); got != padding+redactedMark+ellipsis {
		t.Fatalf("截断处的秘密前缀应遮住: %q", got[len(padding):])
	}
	assertScrubbed(t, NewRedactor("short-then-long-secret", secret), map[string]string{
		"route=/x/cursor-access-HO… total": "route=/x/[REDACTED]… total",
		"a short-then-long-sec… b cursor…": "a [REDACTED]… b [REDACTED]…",
		"exactly four bytes: curs…":        "exactly four bytes: [REDACTED]…",
	})
	// 取所有秘密里最长的那段前缀:更长的秘密只对上结尾 4 字节时,不能挡住较短秘密对上的整段。
	longFirst := NewRedactor("zzzz-the-longest-secret-0123456", "abcd-zzzz-0123")
	if got := longFirst.Scrub("x abcd-zzzz…"); got != "x [REDACTED]…" {
		t.Fatalf("应遮住最长的那段秘密前缀: %q", got)
	}
}

// 反例:普通文本、模型 ID、路径、不带凭据的 URL 在新规则下原样保留;
// 秘密前缀不在截断处(后面没有省略号)或短于 minCutPrefixLength 字节时也不动。
func TestRedactorKeepsOrdinaryText(t *testing.T) {
	redactor := NewRedactor("prov-key-ALPHA-1234567")
	for _, text := range []string{
		"the api key is invalid; check the api-key header, API_KEY docs and api_key_id",
		`{"error":{"code":"invalid_api_key","message":"Incorrect API key provided"}}`,
		"Basic plan quota exceeded; basic auth is disabled; Basic realm=\"api\"",
		// academy 按 base64 解出不含冒号的合法 UTF-8,scherzo 解出含冒号的非法 UTF-8:两条判据各自挡住一类误伤。
		"Basic academy seats; a basic scherzo",
		"model claude-sonnet-4-5 / gpt-5.3-codex / models/gemini-2.5-pro:generateContent not found",
		"open /Users/alice/project/main.go:12: no such file",
		`Post "https://api.example.com/v1/chat/completions": EOF`,
		"wss://api.example.com/v1/responses closed by peer",
		"https://example.com/pkg@v1.2.3/x mailto:alice@example.com alice@example.com",
		"status pro… and prov-key-ALPHA mentioned 请稍候…",
	} {
		if got := redactor.Scrub(text); got != text {
			t.Errorf("普通文本不应被改写:\n got %q\nwant %q", got, text)
		}
	}
}
