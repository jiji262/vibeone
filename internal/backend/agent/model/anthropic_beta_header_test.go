package modeladapter

import (
	"net/http"
	"testing"

	"cursor/internal/modelcaps"
)

func newAnthropicTestRequest(t *testing.T) *http.Request {
	t.Helper()
	httpReq, err := http.NewRequest(http.MethodPost, "https://example.test/v1/messages", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	return httpReq
}

func TestApplyAnthropicBetaHeadersAddsContext1M(t *testing.T) {
	httpReq := newAnthropicTestRequest(t)
	applyAnthropicBetaHeaders(httpReq, "claude-sonnet-4-5-20250929", 1_000_000)
	if got := httpReq.Header.Get("anthropic-beta"); got != modelcaps.AnthropicContext1MBetaHeader {
		t.Fatalf("anthropic-beta = %q, want %q", got, modelcaps.AnthropicContext1MBetaHeader)
	}
}

func TestApplyAnthropicBetaHeadersSkipsDefaultWindow(t *testing.T) {
	httpReq := newAnthropicTestRequest(t)
	applyAnthropicBetaHeaders(httpReq, "claude-sonnet-4-5-20250929", 200_000)
	if got := httpReq.Header.Get("anthropic-beta"); got != "" {
		t.Fatalf("anthropic-beta = %q, want empty", got)
	}
}

func TestApplyAnthropicBetaHeadersSkipsIncapableModel(t *testing.T) {
	httpReq := newAnthropicTestRequest(t)
	applyAnthropicBetaHeaders(httpReq, "claude-3-5-sonnet-20241022", 1_000_000)
	if got := httpReq.Header.Get("anthropic-beta"); got != "" {
		t.Fatalf("anthropic-beta = %q, want empty", got)
	}
}

// 用户自定义请求头里已有的 beta 标记必须保留，不能被覆盖。
func TestApplyAnthropicBetaHeadersPreservesExisting(t *testing.T) {
	httpReq := newAnthropicTestRequest(t)
	httpReq.Header.Set("anthropic-beta", "custom-beta-1")
	applyAnthropicBetaHeaders(httpReq, "claude-sonnet-4-5-20250929", 1_000_000)
	want := "custom-beta-1," + modelcaps.AnthropicContext1MBetaHeader
	if got := httpReq.Header.Get("anthropic-beta"); got != want {
		t.Fatalf("anthropic-beta = %q, want %q", got, want)
	}
}

func TestApplyAnthropicBetaHeadersIsIdempotent(t *testing.T) {
	httpReq := newAnthropicTestRequest(t)
	applyAnthropicBetaHeaders(httpReq, "claude-sonnet-4-5-20250929", 1_000_000)
	applyAnthropicBetaHeaders(httpReq, "claude-sonnet-4-5-20250929", 1_000_000)
	if got := httpReq.Header.Get("anthropic-beta"); got != modelcaps.AnthropicContext1MBetaHeader {
		t.Fatalf("anthropic-beta = %q, want single beta value", got)
	}
}

func TestAnthropicThinkingDisableFallbackDropsThinking(t *testing.T) {
	body := map[string]any{
		"model":         "claude-fable-5",
		"thinking":      map[string]any{"type": "disabled"},
		"output_config": map[string]any{"effort": "xhigh"},
	}
	req := StreamRequest{ThinkingEffort: "disabled"}

	fallback, ok := anthropicThinkingDisableFallbackBody(body, req, http.StatusBadRequest)
	if !ok {
		t.Fatal("fallback not triggered on 400 with thinking disabled")
	}
	if _, exists := fallback["thinking"]; exists {
		t.Fatal("fallback body still carries thinking")
	}
	if _, exists := fallback["output_config"]; exists {
		t.Fatal("fallback body still carries output_config")
	}
	if fallback["model"] != "claude-fable-5" {
		t.Fatalf("fallback lost model field: %+v", fallback)
	}
	if _, exists := body["thinking"]; !exists {
		t.Fatal("original body was mutated")
	}
}

func TestAnthropicThinkingDisableFallbackScope(t *testing.T) {
	disabledBody := map[string]any{"thinking": map[string]any{"type": "disabled"}}
	adaptiveBody := map[string]any{"thinking": map[string]any{"type": "adaptive"}}

	cases := []struct {
		name       string
		body       map[string]any
		req        StreamRequest
		statusCode int
	}{
		{"non-400 status", disabledBody, StreamRequest{ThinkingEffort: "disabled"}, http.StatusUnauthorized},
		{"rate limited", disabledBody, StreamRequest{ThinkingEffort: "disabled"}, http.StatusTooManyRequests},
		{"thinking not disabled", adaptiveBody, StreamRequest{ThinkingEffort: "high"}, http.StatusBadRequest},
		{"empty body", map[string]any{}, StreamRequest{ThinkingEffort: "disabled"}, http.StatusBadRequest},
	}
	for _, testCase := range cases {
		if _, ok := anthropicThinkingDisableFallbackBody(testCase.body, testCase.req, testCase.statusCode); ok {
			t.Fatalf("%s: fallback should not trigger", testCase.name)
		}
	}
}
