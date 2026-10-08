package bridge

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	frontendMessageLimit = 500
	frontendStackLimit   = 2048
	frontendStackFrames  = 20
	frontendFieldLimit   = 200
	// frontendScanLimit 先粗截再脱敏:正则只扫有限长度,超长输入不会放大 CPU。
	frontendScanLimit = 16 * 1024
	// frontendBlobMinLength 起算的「字母+数字」连续串按 base64/hex 形态的令牌处理。
	frontendBlobMinLength = 32
	frontendRedacted      = "[REDACTED]"
	frontendEllipsis      = "…"
)

type frontendSecretRule struct {
	pattern     *regexp.Regexp
	replacement string
}

// frontendSecretRules 按顺序执行:整段 Authorization 值先于单独的 Bearer 令牌,URL 查询串最后整段去掉。
var frontendSecretRules = []frontendSecretRule{
	{regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?)[^"'\r\n,;}]+`), "${1}" + frontendRedacted},
	{regexp.MustCompile(`(?i)\bbearer\s+[^\s"',;]+`), "Bearer " + frontendRedacted},
	{regexp.MustCompile(`(?i)((?:x-api-key|api[-_]?key|[a-z_-]*token|secret|password)["']?\s*[:=]\s*["']?)[^\s"'&,;}]+`), "${1}" + frontendRedacted},
	{regexp.MustCompile(`(?i)([?&]key=)[^&\s#"']+`), "${1}" + frontendRedacted},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}`), frontendRedacted},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]*`), frontendRedacted},
	{regexp.MustCompile(`(https?://[^\s"'?#]+)\?[^\s"'#]*`), "$1"},
}

var frontendBlobPattern = regexp.MustCompile(fmt.Sprintf(`[A-Za-z0-9+_\-]{%d,}={0,2}`, frontendBlobMinLength))

// redactFrontendSecrets 把 Key、令牌、URL 查询串与长 base64/hex 串替换掉;普通报错与产物路径原样保留。
func redactFrontendSecrets(text string) string {
	for _, rule := range frontendSecretRules {
		text = rule.pattern.ReplaceAllString(text, rule.replacement)
	}
	return frontendBlobPattern.ReplaceAllStringFunc(text, redactBlob)
}

// redactBlob 只替换同时含字母和数字的长串:纯字母的长函数名、路径段不是令牌。
func redactBlob(candidate string) string {
	hasDigit := strings.IndexFunc(candidate, unicode.IsDigit) >= 0
	hasLetter := strings.IndexFunc(candidate, unicode.IsLetter) >= 0
	if hasDigit && hasLetter {
		return frontendRedacted
	}
	return candidate
}

// sanitizeFrontendError 先限长再脱敏,得到可以写进日志的字段;kind 只认闭集。
func sanitizeFrontendError(report FrontendErrorReport) frontendErrorEntry {
	stack := firstLines(truncateUTF8(report.Stack, frontendScanLimit), frontendStackFrames)
	return frontendErrorEntry{
		kind:    normalizeFrontendKind(report.Kind),
		message: scrubFrontendText(report.Message, frontendMessageLimit),
		stack:   scrubFrontendText(stack, frontendStackLimit),
		info:    scrubFrontendText(report.Info, frontendFieldLimit),
		route:   scrubFrontendText(stripRouteQuery(report.Route), frontendFieldLimit),
	}
}

func normalizeFrontendKind(kind string) string {
	if frontendErrorKinds[kind] {
		return kind
	}
	return frontendErrorKindUnknown
}

func scrubFrontendText(text string, limit int) string {
	text = truncateUTF8(strings.TrimSpace(text), frontendScanLimit)
	return truncateUTF8(redactFrontendSecrets(text), limit)
}

// stripRouteQuery 只留路由路径:查询串与片段可能带参数值,排障用不上。
func stripRouteQuery(route string) string {
	if index := strings.IndexAny(route, "?#"); index >= 0 {
		return route[:index]
	}
	return route
}

func firstLines(text string, count int) string {
	lines := strings.SplitN(text, "\n", count+1)
	if len(lines) > count {
		lines = lines[:count]
	}
	return strings.Join(lines, "\n")
}

// truncateUTF8 按字节截到 limit 以内(含省略号),不切坏多字节字符。
func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit - len(frontendEllipsis)
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + frontendEllipsis
}
