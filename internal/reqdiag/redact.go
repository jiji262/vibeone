package reqdiag

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	// minSecretLength 以下的「秘密」不参与精确替换:空串会让 ReplaceAll 在每个字符间插入标记,
	// 过短的值(如 "1")会把正常文本打碎。
	minSecretLength = 8
	// maxErrorRunes 是错误摘要的最大字数,先脱敏后截断。
	maxErrorRunes = 200
	// maxFieldRunes 是 Route、RequestID、Model 等外来字段的最大字数。
	maxFieldRunes = 256
	// maxStoredErrorRunes 是记录时保留的错误文本上限,远大于 maxErrorRunes:
	// 输出时补上秘密来源再脱敏一遍,之后才截到 maxErrorRunes。
	maxStoredErrorRunes = 2048
	redactedMark        = "[REDACTED]"
	ellipsis            = "…"
)

var (
	bearerPattern   = regexp.MustCompile(`(?i)\bbearer\s+[^\s"',;]+`)
	skKeyPattern    = regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}`)
	jwtPattern      = regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]*`)
	urlQueryPattern = regexp.MustCompile(`(https?://[^\s"'?#]+)\?[^\s"'#]*`)
	// apiKeyHeaderPattern 认 x-api-key、api-key、x-goog-api-key 这类头名后跟 : 或 = 的取值(含 JSON 引号写法)。
	apiKeyHeaderPattern = regexp.MustCompile(`(?i)\b([a-z0-9-]*api-key["']?\s*[:=]\s*["']?)[^\s"',;]+`)
)

// Redactor 去掉错误摘要中的密钥、令牌与 URL query。
type Redactor struct {
	secrets []string
}

// NewRedactor 收下要精确替换的秘密;空串与过短的值被跳过,按长度从长到短替换。
func NewRedactor(secrets ...string) *Redactor {
	seen := map[string]bool{}
	kept := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		secret = strings.TrimSpace(secret)
		if len(secret) < minSecretLength || seen[secret] {
			continue
		}
		seen[secret] = true
		kept = append(kept, secret)
	}
	sort.Slice(kept, func(i, j int) bool { return len(kept[i]) > len(kept[j]) })
	return &Redactor{secrets: kept}
}

// Redact 依次替换已知秘密、令牌形态与 URL query,再清掉控制字符压成单行并截断到 maxErrorRunes 字。
func (redactor *Redactor) Redact(text string) string {
	return TruncateRunes(redactor.Scrub(text), maxErrorRunes)
}

// RedactTo 与 Redact 规则相同,截断上限由调用方给出(先脱敏后截断);limit 须为正数。
func (redactor *Redactor) RedactTo(text string, limit int) string {
	return TruncateRunes(redactor.Scrub(text), limit)
}

// Scrub 与 Redact 规则相同,只脱敏、压成单行,不截断。调用方要补自己的规则时在 Scrub 之后、
// TruncateRunes 之前做,否则跨过截断边界的片段会留下前缀。
func (redactor *Redactor) Scrub(text string) string {
	if text == "" {
		return ""
	}
	for _, secret := range redactor.secrets {
		text = strings.ReplaceAll(text, secret, redactedMark)
	}
	text = bearerPattern.ReplaceAllString(text, "Bearer "+redactedMark)
	text = skKeyPattern.ReplaceAllString(text, redactedMark)
	text = jwtPattern.ReplaceAllString(text, redactedMark)
	text = apiKeyHeaderPattern.ReplaceAllString(text, "${1}"+redactedMark)
	text = urlQueryPattern.ReplaceAllString(text, "$1")
	return cleanControl(text)
}

// limitField 先限长再清控制字符:Route、RequestID、Model 等来自客户端或上游,
// 不限长会让单个请求撑大环形缓冲与 requests.log,不清控制字符会在日志里伪造行。
func limitField(text string) string {
	return cleanControl(TruncateRunes(text, maxFieldRunes))
}

// cleanControl 把控制字符(换行、ESC、DEL、C1 等)换成空格,压成单行;没有时原样返回。
func cleanControl(text string) string {
	if strings.IndexFunc(text, unicode.IsControl) < 0 {
		return text
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// TruncateRunes 截到 limit 字并补省略号;只扫描前 limit 字,超长输入不做整串解码。limit 须为正数。
func TruncateRunes(text string, limit int) string {
	count := 0
	for offset := range text {
		if count == limit {
			return text[:offset] + ellipsis
		}
		count++
	}
	return text
}
