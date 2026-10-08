package reqdiag

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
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
	// minCutPrefixLength 是截断处残留秘密前缀的最短遮蔽长度(字节):更短的前缀泄露不了什么,
	// 却容易与省略号前的普通文本撞上。
	minCutPrefixLength = 4
	redactedMark       = "[REDACTED]"
	ellipsis           = "…"
	// credentialValue 匹配头取值:止于空白、引号、逗号、分号与 &;反斜杠只在后面紧跟这些字符时才停
	// (转义的收尾引号原样保留),值中间的反斜杠连同后半段一起遮住。
	credentialValue = `(?:[^\s"',;&\\]|\\+[^\s"',;&\\])+`
	// urlScheme 认任意 scheme(http、ws、socks5……)后的 ://,斜杠可带 JSON 转义(:\/\/)。
	urlScheme = `\b[a-zA-Z][a-zA-Z0-9+.\-]*:(?:\\*/){2}`
)

var (
	// bearerPattern 认 Bearer 后跟空白或冒号(`Bearer:token`)的令牌。
	bearerPattern = regexp.MustCompile(`(?i)\bbearer(?:\s*:\s*|\s+)[^\s"',;]+`)
	// basicPattern 认 Basic 后的 base64 取值;是不是凭据交给 isBasicCredential 再判。
	basicPattern = regexp.MustCompile(`(?i)\b(basic\s+)([A-Za-z0-9+/_\-]+=*)`)
	skKeyPattern = regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}`)
	jwtPattern   = regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]*`)
	// urlUserinfoPattern 认 host 前的 user:password@;密码里未编码的 @ 按最后一个算(同 net/url)。
	urlUserinfoPattern = regexp.MustCompile(`(` + urlScheme + `)[^\s/?#"'\\]+@`)
	// urlQueryPattern 去掉 URL 的整段 query;\u0026 这类转义照样去掉,止于转义的收尾引号。
	urlQueryPattern = regexp.MustCompile(`(` + urlScheme + `[^\s"'?#]+)\?(?:[^\s"'#\\]|\\+[^\s"'#\\])*`)
	// apiKeyHeaderPattern 认以 api-key、api_key、apikey 结尾的名字(x-api-key、OPENAI_API_KEY、apiKey 等)
	// 后跟 : 或 = 的取值。分隔符两侧跳过任意层引号与 JSON 转义反斜杠(`{\"x-api-key\":\"…\"}`)。
	apiKeyHeaderPattern = regexp.MustCompile(`(?i)\b([a-z0-9_-]*api[-_]?key[\\"']*\s*[:=]\s*[\\"']*)` + credentialValue)
)

// Redactor 去掉错误摘要中的密钥、令牌与 URL 里的凭据(userinfo、query)。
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

// Redact 依次替换已知秘密(含截断处残留的前缀)、令牌形态与 URL 凭据,再清掉控制字符压成单行并截断到 maxErrorRunes 字。
func (redactor *Redactor) Redact(text string) string {
	return TruncateRunes(redactor.Scrub(text), maxErrorRunes)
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
	text = redactor.redactCutPrefixes(text)
	text = bearerPattern.ReplaceAllString(text, "Bearer "+redactedMark)
	text = redactBasicCredentials(text)
	text = skKeyPattern.ReplaceAllString(text, redactedMark)
	text = jwtPattern.ReplaceAllString(text, redactedMark)
	text = apiKeyHeaderPattern.ReplaceAllString(text, "${1}"+redactedMark)
	text = urlUserinfoPattern.ReplaceAllString(text, "${1}"+redactedMark+"@")
	text = urlQueryPattern.ReplaceAllString(text, "$1")
	return cleanControl(text)
}

// redactCutPrefixes 遮住截断处残留的已知秘密前缀:外来字段在记录时截到 256 字、app.log 失败行截到 200 字,
// 当时还不认得的秘密只剩省略号前的一段前缀,精确替换对不上。只看紧挨省略号的结尾,别处的前缀不动。
func (redactor *Redactor) redactCutPrefixes(text string) string {
	if len(redactor.secrets) == 0 || !strings.Contains(text, ellipsis) {
		return text
	}
	pieces := strings.Split(text, ellipsis)
	for index := range pieces[:len(pieces)-1] {
		pieces[index] = redactor.redactTrailingPrefix(pieces[index])
	}
	return strings.Join(pieces, ellipsis)
}

// redactTrailingPrefix 把结尾处最长的已知秘密前缀(不短于 minCutPrefixLength 字节)换成标记。
func (redactor *Redactor) redactTrailingPrefix(text string) string {
	longest := 0
	for _, secret := range redactor.secrets {
		for length := min(len(secret), len(text)); length > longest && length >= minCutPrefixLength; length-- {
			if strings.HasSuffix(text, secret[:length]) {
				longest = length
				break
			}
		}
	}
	if longest == 0 {
		return text
	}
	return text[:len(text)-longest] + redactedMark
}

// redactBasicCredentials 只遮 Basic 后能解出凭据的取值,「Basic plan」这类普通单词原样保留。
func redactBasicCredentials(text string) string {
	return basicPattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := basicPattern.FindStringSubmatch(match)
		if !isBasicCredential(parts[2]) {
			return match
		}
		return parts[1] + redactedMark
	})
}

// isBasicCredential 判定取值是否为 base64 编码、含冒号的 UTF-8 文本(RFC 7617 的 user:password)。
// 普通英文单词按 base64 解出来几乎都是非法 UTF-8,很难同时满足两条。
func isBasicCredential(value string) bool {
	value = strings.TrimRight(value, "=")
	for _, encoding := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if decoded, err := encoding.DecodeString(value); err == nil {
			return utf8.Valid(decoded) && bytes.IndexByte(decoded, ':') >= 0
		}
	}
	return false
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
