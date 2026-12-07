package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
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

type benchmarkStreamAdapter func(context.Context, modeladapter.StreamRequest, func(modeladapter.ModelEvent) error) error

func (adapter benchmarkStreamAdapter) Stream(ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
	return adapter(ctx, req, sink)
}

func useBenchmarkStreamAdapter(t *testing.T, adapter benchmarkStreamAdapter) {
	t.Helper()
	original := newModelAdapterTestOpenAIAdapter
	newModelAdapterTestOpenAIAdapter = func() modeladapter.ModelAdapter { return adapter }
	t.Cleanup(func() { newModelAdapterTestOpenAIAdapter = original })
}

func loginBenchmarkLocalCodexFixture(t *testing.T) string {
	t.Helper()
	// Fixture HOME is restored before this cleanup, leaving an empty isolated cache.
	t.Setenv("HOME", t.TempDir())
	t.Cleanup(func() { codexauth.Load() })
	return loginLocalCodexFixture(t)
}

func localCodexBenchmarkAdapter() serverconfig.ModelAdapterConfig {
	return serverconfig.ModelAdapterConfig{
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		CredentialSource: serverconfig.CredentialSourceLocalCodex,
		ModelID:          "gpt-5.5",
		DisplayName:      "GPT-5.5",
		TooltipData:      "Local Codex benchmark fixture",
		ReasoningEffort:  "medium",
		OpenAIEndpoint:   "/v1/responses",
	}
}

func TestBenchmarkInjectsLocalCodexCredentialsWithoutChangingConfig(t *testing.T) {
	token := loginBenchmarkLocalCodexFixture(t)
	var captured modeladapter.StreamRequest
	useBenchmarkStreamAdapter(t, func(_ context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		captured = req
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "1 2 3"}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, OutputTokens: 3})
	})

	adapter := localCodexBenchmarkAdapter()
	original := adapter
	service := &ProxyService{}
	result, err := service.TestModelAdapter(adapter)
	if err != nil || result.Status != string(ModelAdapterTestStatusSuccess) {
		t.Fatalf("benchmark = %#v, error = %v", result, err)
	}
	if captured.APIKey != token || captured.CredentialSource != modeladapter.LocalCodexCredentialSource {
		t.Fatal("benchmark must inject the runtime token and retain the local Codex credential source")
	}
	if captured.OpenAIEndpoint != "/v1/responses" {
		t.Fatalf("endpoint = %q, want Responses", captured.OpenAIEndpoint)
	}
	if result.OutputTokens != 3 || result.RawResponse != "1 2 3" {
		t.Fatalf("benchmark metrics = %#v", result)
	}
	if adapter != original || adapter.APIKey != "" || result.RequestHash != buildModelAdapterTestRequestHash(original) {
		t.Fatal("runtime credentials must not change config or benchmark identity")
	}
}

func TestBenchmarkLocalCodexWithoutLoginShowsActionableError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()
	called := false
	useBenchmarkStreamAdapter(t, func(context.Context, modeladapter.StreamRequest, func(modeladapter.ModelEvent) error) error {
		called = true
		return errors.New("unexpected upstream call")
	})

	result, err := (&ProxyService{}).TestModelAdapter(localCodexBenchmarkAdapter())
	if err == nil || result.Status != string(ModelAdapterTestStatusError) {
		t.Fatalf("benchmark = %#v, error = %v", result, err)
	}
	if called {
		t.Fatal("missing local credentials must fail before calling the adapter")
	}
	for _, text := range []string{result.Error, result.SummaryText, result.RawResponse} {
		if !strings.Contains(text, "codex login") {
			t.Fatalf("missing actionable login hint in %q", text)
		}
	}
	if result.HTTPStatus != 0 {
		t.Fatalf("local preflight failure must not invent an upstream status: %d", result.HTTPStatus)
	}
}

func TestBenchmarkLocalCodexPersistsWithoutToken(t *testing.T) {
	token := loginBenchmarkLocalCodexFixture(t)
	useBenchmarkStreamAdapter(t, func(context.Context, modeladapter.StreamRequest, func(modeladapter.ModelEvent) error) error {
		return fmt.Errorf(`openai adapter status=403 body={"error":{"message":"forbidden for %s"}}`, token)
	})
	path := filepath.Join(t.TempDir(), "model-tests.json")
	service := &ProxyService{modelTestStorePath: path}
	result, err := service.TestModelAdapter(localCodexBenchmarkAdapter())
	if err == nil || result.HTTPStatus != 403 {
		t.Fatalf("benchmark = %#v, error = %v", result, err)
	}
	for _, text := range []string{err.Error(), result.Error, result.SummaryText, result.RawResponse} {
		if strings.Contains(text, token) || !strings.Contains(text, "[REDACTED]") {
			t.Fatal("returned local Codex failure must redact the runtime token")
		}
	}
	content := readStoreFile(t, path)
	if strings.Contains(content, token) || !strings.Contains(content, "[REDACTED]") {
		t.Fatal("persisted local Codex failure must redact the runtime token")
	}
}

func TestBenchmarkLocalCodexRedactionPreservesErrorClassification(t *testing.T) {
	token := loginBenchmarkLocalCodexFixture(t)
	dnsErr := &net.DNSError{Err: "no such host", Name: "example.test", IsNotFound: true}
	cases := []struct {
		name    string
		cause   error
		summary string
	}{
		{
			name: "dns",
			cause: &url.Error{
				Op: "Post", URL: modeladapter.LocalCodexResponsesURL, Err: dnsErr,
			},
			summary: "测试失败 · 连不上上游 · 域名解析失败",
		},
		{name: "deadline", cause: context.DeadlineExceeded, summary: "测试超时"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			useBenchmarkStreamAdapter(t, func(context.Context, modeladapter.StreamRequest, func(modeladapter.ModelEvent) error) error {
				return fmt.Errorf("runtime token=%s: %w", token, test.cause)
			})
			path := filepath.Join(t.TempDir(), "model-tests.json")
			service := &ProxyService{modelTestStorePath: path}
			result, err := service.TestModelAdapter(localCodexBenchmarkAdapter())
			if !errors.Is(err, test.cause) {
				t.Fatalf("redaction must retain the original error chain: %v", err)
			}
			if test.name == "dns" {
				var captured *net.DNSError
				if !errors.As(err, &captured) || captured != dnsErr {
					t.Fatal("redaction must retain the typed DNS error")
				}
			}
			if result.SummaryText != test.summary || result.HTTPStatus != 0 {
				t.Fatalf("unexpected transport classification: %#v", result)
			}
			for _, text := range []string{err.Error(), result.Error, result.SummaryText, result.RawResponse, readStoreFile(t, path)} {
				if strings.Contains(text, token) {
					t.Fatal("redacted transport failure must not expose the runtime token")
				}
			}
		})
	}
}
