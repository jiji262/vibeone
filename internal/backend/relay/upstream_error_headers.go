package relay

import (
	"net/http"
	"strings"
)

// upstreamErrorHeaderNames 是规范化上游错误体时仍要原样带回的头(小写):
// 客户端 SDK 靠它们决定退避时长与排查请求,规范化不能把它们丢掉。
var upstreamErrorHeaderNames = map[string]bool{
	"retry-after":    true,
	"retry-after-ms": true,
	"x-request-id":   true,
	"request-id":     true,
}

var upstreamErrorHeaderPrefixes = []string{"x-ratelimit-", "anthropic-ratelimit-"}

// copyUpstreamErrorHeaders 只复制限流与请求 ID 相关头,其余上游头不透传(纯加法)。
func copyUpstreamErrorHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		if !isUpstreamErrorHeader(key) {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func isUpstreamErrorHeader(key string) bool {
	lower := strings.ToLower(key)
	if upstreamErrorHeaderNames[lower] {
		return true
	}
	for _, prefix := range upstreamErrorHeaderPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
