package relay

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// TestConvertedErrorKeepsRetryAfterAndRateLimitHeaders:转换路径(chat-only 渠道接 Codex)
// 规范化上游错误体时,把限流与请求 ID 相关头原样带回;其余上游头仍不透传,也不加 VibeOne 标记。
func TestConvertedErrorKeepsRetryAfterAndRateLimitHeaders(t *testing.T) {
	rateLimitHeaders := map[string]string{
		"Retry-After":                            "30",
		"Retry-After-Ms":                         "30000",
		"X-Ratelimit-Limit-Requests":             "100",
		"X-Ratelimit-Remaining-Tokens":           "0",
		"Anthropic-Ratelimit-Requests-Remaining": "0",
		"X-Request-Id":                           "req_123",
		"Request-Id":                             "req_456",
	}
	bodies := []string{`{"error":{"message":"slow down","type":"rate_limit_error"}}`, "plain slow down"}
	for _, body := range bodies {
		headers := map[string]string{"Content-Type": "application/json", "X-Custom": "keep-out", "Set-Cookie": "a=b"}
		for key, value := range rateLimitHeaders {
			headers[key] = value
		}
		upstream := fixedUpstream(t, fixedUpstreamResponse{status: http.StatusTooManyRequests, headers: headers, body: body})
		host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
		recorder := serveRelay(host, postRelay("/codex/v1/responses", strings.NewReader(`{"model":"vibeone-main","input":"hi"}`)))
		if recorder.Code != http.StatusTooManyRequests {
			t.Fatalf("应透传上游状态码,得到 %d", recorder.Code)
		}
		want := http.Header{"Content-Type": {"application/json"}}
		for key, value := range rateLimitHeaders {
			want.Set(key, value)
		}
		if !reflect.DeepEqual(recorder.Header(), want) {
			t.Fatalf("响应头应恰好是 Content-Type + 限流相关头:\n got=%v\nwant=%v", recorder.Header(), want)
		}
		if message := decodeRelayError(t, recorder).Error.Message; message != "slow down" && message != "plain slow down" {
			t.Fatalf("上游原话不得改动: %q", message)
		}
	}
}
