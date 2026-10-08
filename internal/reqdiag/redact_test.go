package reqdiag

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// 空串与过短的秘密必须被跳过:strings.ReplaceAll 遇到空串会在每个字符之间插入替换标记,
// 本机 Codex 渠道的 apiKey 恒为空、未登录时 token 也为空,不跳过整条摘要就成了乱码。
func TestRedactorSkipsEmptySecrets(t *testing.T) {
	redactor := NewRedactor("", "   ", "short", "upstream-secret-value")
	got := redactor.Redact("连接失败 upstream-secret-value 之后")
	if got != "连接失败 [REDACTED] 之后" {
		t.Fatalf("空串或过短秘密不应参与替换: %q", got)
	}
	if plain := NewRedactor("").Redact("abc"); plain != "abc" {
		t.Fatalf("只有空秘密时原文应不变: %q", plain)
	}
}

func TestRedactorRemovesTokenPatternsAndURLQuery(t *testing.T) {
	cases := map[string]string{
		"Authorization: Bearer abcdefghijklmnop end":                  "Authorization: Bearer [REDACTED] end",
		"key sk-ant-api03-ABCDEFGHIJKL rejected":                      "key [REDACTED] rejected",
		"jwt eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl x":     "jwt [REDACTED] x",
		`Post "https://api.example.com/v1/m?key=AIzaSECRET&x=1": EOF`: `Post "https://api.example.com/v1/m": EOF`,
		"多行\n错误\r\n文本":                                                "多行 错误  文本",
	}
	redactor := NewRedactor()
	for input, want := range cases {
		if got := redactor.Redact(input); got != want {
			t.Fatalf("Redact(%q) = %q, want %q", input, got, want)
		}
	}
}

// 先脱敏再截断:秘密跨越截断边界时不得留下前缀残片。
func TestRedactorTruncatesAfterRedaction(t *testing.T) {
	secret := "upstream-secret-value-0123456789"
	input := strings.Repeat("a", maxErrorRunes-5) + secret
	got := NewRedactor(secret).Redact(input)
	if strings.Contains(got, "upstream") {
		t.Fatalf("截断边界处残留秘密前缀: %q", got)
	}
	if utf8.RuneCountInString(got) > maxErrorRunes+1 {
		t.Fatalf("摘要应截断到 %d 字: %d", maxErrorRunes, utf8.RuneCountInString(got))
	}
	long := strings.Repeat("错", maxErrorRunes*2)
	if got := NewRedactor().Redact(long); utf8.RuneCountInString(got) != maxErrorRunes+1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("超长摘要应截断并以省略号结尾: %d %q", utf8.RuneCountInString(got), got[len(got)-6:])
	}
}

// x-api-key / api-key 这类请求头写法:值不一定带 sk- 前缀(Anthropic 兼容渠道、自建网关),
// 形态规则认不出值本身,只能靠「头名 + 分隔符」定位,把后面的值整段遮住。
func TestRedactorRemovesAPIKeyHeaderValues(t *testing.T) {
	cases := map[string]string{
		"x-api-key: gateway-token-0123 rejected":      "x-api-key: [REDACTED] rejected",
		`{"X-Api-Key":"gateway-token-0123","a":1}`:    `{"X-Api-Key":"[REDACTED]","a":1}`,
		"Api-Key=gateway-token-0123; other=1":         "Api-Key=[REDACTED]; other=1",
		"x-goog-api-key: AIzaGatewayToken0123":        "x-goog-api-key: [REDACTED]",
		"the api-key header is missing, check config": "the api-key header is missing, check config",
		// 日志里把 JSON 正文再当字符串打出来时,引号带反斜杠转义;转义层数不定,两侧都要跳过。
		`body="{\"x-api-key\":\"gateway-token-0123\"}"`:  `body="{\"x-api-key\":\"[REDACTED]\"}"`,
		`{\\\"x-api-key\\\":\\\"gateway-token-0123\\\"}`: `{\\\"x-api-key\\\":\\\"[REDACTED]\\\"}`,
	}
	redactor := NewRedactor()
	for input, want := range cases {
		if got := redactor.Redact(input); got != want {
			t.Fatalf("Redact(%q) = %q, want %q", input, got, want)
		}
	}
}

// Scrub 与 Redact 同一套脱敏规则,只是不截断;截断交给 TruncateRunes,
// 调用方要在两步之间补自己的规则(诊断信息隐藏 host)时,必须在截断之前做完。
func TestScrubDoesNotTruncateAndTruncateRunesCutsAfter(t *testing.T) {
	secret := "upstream-secret-value-0123456789"
	long := strings.Repeat("a", maxErrorRunes*3) + " " + secret
	got := NewRedactor(secret).Scrub(long)
	if strings.Contains(got, "upstream-secret") || !strings.HasSuffix(got, " "+redactedMark) {
		t.Fatalf("Scrub 应脱敏且不截断: %q", got[len(got)-40:])
	}
	if cut := TruncateRunes(strings.Repeat("错", 10), 4); cut != "错错错错…" {
		t.Fatalf("超过上限应截断并补省略号: %q", cut)
	}
	if kept := TruncateRunes("错错", 4); kept != "错错" {
		t.Fatalf("不超过上限应原样返回: %q", kept)
	}
}
