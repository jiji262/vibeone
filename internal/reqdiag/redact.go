package reqdiag

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	// minSecretLength 以下的「秘密」不参与精确替换:空串会让 ReplaceAll 在每个字符间插入标记,
	// 过短的值(如 "1")会把正常文本打碎。
	minSecretLength = 8
	// maxErrorRunes 是错误摘要的最大字数,先脱敏后截断。
	maxErrorRunes = 200
	redactedMark  = "[REDACTED]"
	ellipsis      = "…"
)

var (
	bearerPattern   = regexp.MustCompile(`(?i)\bbearer\s+[^\s"',;]+`)
	skKeyPattern    = regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}`)
	jwtPattern      = regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]*`)
	urlQueryPattern = regexp.MustCompile(`(https?://[^\s"'?#]+)\?[^\s"'#]*`)
	lineBreaks      = strings.NewReplacer("\r", " ", "\n", " ")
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

// Redact 依次替换已知秘密、令牌形态与 URL query,再压成单行并截断到 maxErrorRunes 字。
func (redactor *Redactor) Redact(text string) string {
	if text == "" {
		return ""
	}
	for _, secret := range redactor.secrets {
		text = strings.ReplaceAll(text, secret, redactedMark)
	}
	text = bearerPattern.ReplaceAllString(text, "Bearer "+redactedMark)
	text = skKeyPattern.ReplaceAllString(text, redactedMark)
	text = jwtPattern.ReplaceAllString(text, redactedMark)
	text = urlQueryPattern.ReplaceAllString(text, "$1")
	return truncateRunes(lineBreaks.Replace(text), maxErrorRunes)
}

func truncateRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit]) + ellipsis
}
