// passthrough_url.go 负责中继非补全透传路径的上游地址拼接,版本段判定与补全端点规则同源。
package modeladapter

import (
	"net/url"
	"strings"
)

// OpenAIPassthroughURL 拼接 Codex 透传地址。base 以 /vN 结尾且 rest 以 /vM/ 开头时
// 去掉 rest 的版本段(OpenAIEndpointURL 规则 2),其余情况原样拼接。
func OpenAIPassthroughURL(baseURL string, rest string) string {
	base := strings.TrimRight(baseURL, "/")
	if joined, ok := joinStrippingVersion(base, rest); ok {
		return joined
	}
	return base + rest
}

// AnthropicPassthroughURL 拼接 Claude 透传地址。版本判定与 AnthropicEndpointURL 一致:
// 解析后路径末段是 /vN(大小写不敏感)才去掉 rest 的版本段;解析不出 host 时不判版本。
func AnthropicPassthroughURL(baseURL string, rest string) string {
	base := strings.TrimRight(baseURL, "/")
	if anthropicBaseHasVersion(baseURL) {
		if stripped, ok := stripEndpointVersionPrefix(rest); ok {
			return base + stripped
		}
	}
	return base + rest
}

// joinStrippingVersion 是 OpenAIEndpointURL 的规则 2:base 末段是 /vN 时剥掉 path 开头的 /vM/。
func joinStrippingVersion(base string, path string) (string, bool) {
	if _, ok := trailingVersionSegment(base); !ok {
		return "", false
	}
	stripped, ok := stripEndpointVersionPrefix(path)
	if !ok {
		return "", false
	}
	return base + stripped, true
}

func anthropicBaseHasVersion(baseURL string) bool {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || strings.TrimSpace(parsed.Host) == "" {
		return false
	}
	return anthropicPathHasVersion(strings.TrimRight(parsed.Path, "/"))
}

// anthropicPathHasVersion 是 anthropicEndpointURL 判定「路径已带版本段」的唯一实现。
func anthropicPathHasVersion(pathValue string) bool {
	_, ok := trailingVersionSegment(strings.ToLower(pathValue))
	return ok
}
