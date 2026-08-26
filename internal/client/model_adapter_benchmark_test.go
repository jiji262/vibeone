package client

import (
	"errors"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func baseBenchmarkAdapter() serverconfig.ModelAdapterConfig {
	return serverconfig.ModelAdapterConfig{
		Type:                    "anthropic",
		BaseURL:                 "https://example.test/api",
		APIKey:                  "key-1",
		ModelID:                 "claude-fable-5",
		DisplayName:             "claude-fable-5",
		ContextWindowTokens:     1_000_000,
		AnthropicThinkingEffort: "xhigh",
	}
}

// 同一上游模型配成两条记录（不同显示名）时，adapterID 会不同。
// requestHash 必须同步区分，否则前端按 hash 回退查找会串台，
// 且改名后的旧结果无法被判定为过期。
func TestRequestHashDistinguishesDisplayName(t *testing.T) {
	first := baseBenchmarkAdapter()
	second := baseBenchmarkAdapter()
	second.DisplayName = "Claude"

	firstHash := buildModelAdapterTestRequestHash(first)
	secondHash := buildModelAdapterTestRequestHash(second)
	if firstHash == secondHash {
		t.Fatalf("hash collision between display names: %s", firstHash)
	}

	firstID := buildModelAdapterTestCacheKey(first, firstHash)
	secondID := buildModelAdapterTestCacheKey(second, secondHash)
	if firstID == secondID {
		t.Fatalf("adapter id collision between display names: %s", firstID)
	}
}

func TestRequestHashStableForIdenticalAdapters(t *testing.T) {
	if buildModelAdapterTestRequestHash(baseBenchmarkAdapter()) != buildModelAdapterTestRequestHash(baseBenchmarkAdapter()) {
		t.Fatal("hash is not stable for identical adapters")
	}
}

func TestLocalCodexRequestHashMatchesFrontendSentinel(t *testing.T) {
	adapter := serverconfig.ModelAdapterConfig{
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		CredentialSource: serverconfig.CredentialSourceLocalCodex,
		ModelID:          "gpt-5.6-luna",
		DisplayName:      "gpt-5.6-luna",
		ReasoningEffort:  "medium",
		OpenAIEndpoint:   "/v1/responses",
	}
	frontendEquivalent := adapter
	frontendEquivalent.CredentialSource = ""
	frontendEquivalent.APIKey = serverconfig.CredentialSourceLocalCodex

	got := buildModelAdapterTestRequestHash(adapter)
	want := buildModelAdapterTestRequestHash(frontendEquivalent)
	if got != want {
		t.Fatalf("local Codex request hash = %s, want frontend sentinel hash %s", got, want)
	}
	if key := buildModelAdapterTestCacheKey(adapter, got); strings.HasPrefix(key, "invalid:") {
		t.Fatalf("local Codex adapter used fallback cache key %q", key)
	}
}

func TestRequestHashTracksRequestShapingFields(t *testing.T) {
	cases := map[string]func(*serverconfig.ModelAdapterConfig){
		"contextWindowTokens":     func(a *serverconfig.ModelAdapterConfig) { a.ContextWindowTokens = 200_000 },
		"anthropicMaxTokens":      func(a *serverconfig.ModelAdapterConfig) { a.AnthropicMaxTokens = 32_000 },
		"anthropicThinkingEffort": func(a *serverconfig.ModelAdapterConfig) { a.AnthropicThinkingEffort = "low" },
		"modelID":                 func(a *serverconfig.ModelAdapterConfig) { a.ModelID = "claude-opus-5" },
	}
	baseHash := buildModelAdapterTestRequestHash(baseBenchmarkAdapter())
	for name, mutate := range cases {
		adapter := baseBenchmarkAdapter()
		mutate(&adapter)
		if buildModelAdapterTestRequestHash(adapter) == baseHash {
			t.Fatalf("hash did not change after mutating %s", name)
		}
	}
}

// 摘要行是用户默认唯一可见的信息，必须携带状态码与上游错误类型。
func TestErrorSummaryExposesUpstreamDiagnostics(t *testing.T) {
	err := errors.New(`anthropic stream status=400 body={"type":"error","error":{"type":"api_error","message":"thinking disabled is not supported"}}`)
	summary := buildModelAdapterTestErrorSummary(err)
	for _, fragment := range []string{"HTTP 400", "api_error", "thinking disabled is not supported"} {
		if !strings.Contains(summary, fragment) {
			t.Fatalf("summary %q missing fragment %q", summary, fragment)
		}
	}
}

func TestErrorSummaryFallsBackWhenUndiagnosable(t *testing.T) {
	if got := buildModelAdapterTestErrorSummary(errors.New("boom")); got != "测试失败" {
		t.Fatalf("summary = %q, want 测试失败", got)
	}
	if got := buildModelAdapterTestErrorSummary(errors.New(modelAdapterTestEmptyTextError)); got != "无正文返回" {
		t.Fatalf("summary = %q, want 无正文返回", got)
	}
}
