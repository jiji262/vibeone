package modeladapter

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/codexauth"
	legacyruntime "cursor/internal/runtime"
)

func TestSanitizeCodexResponsesBodyStripsForbiddenParams(t *testing.T) {
	body := map[string]any{
		"model":                "codex-auto-review",
		"temperature":          0.7,
		"top_p":                0.9,
		"max_output_tokens":    1024,
		"metadata":             map[string]any{"a": "b"},
		"previous_response_id": "resp_1",
		"prompt_cache_key":     "cursor:c1",
		"store":                true,
		"stream":               false,
		"input": []any{
			map[string]any{"role": "system", "content": "系统指令"},
			map[string]any{"role": "user", "content": "你好"},
		},
	}
	SanitizeCodexResponsesBody(body)
	for _, key := range []string{"temperature", "top_p", "max_output_tokens", "metadata", "previous_response_id", "prompt_cache_key"} {
		if _, exists := body[key]; exists {
			t.Fatalf("违禁参数 %s 应被剥除", key)
		}
	}
	if body["store"] != false {
		t.Fatalf("store 必须强制 false,得到 %v", body["store"])
	}
	if body["stream"] != true {
		t.Fatalf("stream 必须强制 true,得到 %v", body["stream"])
	}
	input := body["input"].([]any)
	if role := input[0].(map[string]any)["role"]; role != "developer" {
		t.Fatalf("system 应改写为 developer,得到 %v", role)
	}
	if role := input[1].(map[string]any)["role"]; role != "user" {
		t.Fatalf("user 不应被改写,得到 %v", role)
	}
}

func TestSanitizeCodexResponsesBodyToleratesMissingFields(t *testing.T) {
	body := map[string]any{"model": "gpt-5.5"}
	SanitizeCodexResponsesBody(body)
	if body["store"] != false || body["stream"] != true {
		t.Fatalf("空体也要覆写 store/stream: %#v", body)
	}
	SanitizeCodexResponsesBody(nil) // 不 panic
}

func TestResolveResponsesRequestURLOverridesLocalCodex(t *testing.T) {
	local := StreamRequest{CredentialSource: LocalCodexCredentialSource, OpenAIEndpoint: "/v1/responses"}
	if got := resolveResponsesRequestURL(local, "https://chatgpt.com/backend-api/codex"); got != LocalCodexResponsesURL {
		t.Fatalf("本机账号渠道应恒用固定端点,得到 %q", got)
	}
	regular := StreamRequest{OpenAIEndpoint: "/v1/responses"}
	if got := resolveResponsesRequestURL(regular, "https://api.example.com/v1"); got != "https://api.example.com/v1/responses" {
		t.Fatalf("普通渠道应走既有推导,得到 %q", got)
	}
}

// —— 以下为 Task 3 追加 ——

// fakeCodexJWT 构造结构合法、签名随意的 JWT,exp 与 chatgpt_plan_type 放在
// 嵌套 auth claim 下,与真实 token 布局一致。测试绝不使用真实凭据。
func fakeCodexJWT(t *testing.T, exp int64, planType string) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payload, err := json.Marshal(map[string]any{
		"exp":                         exp,
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": planType},
	})
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".fake-signature"
}

// writeCodexAuthFixture 在临时 HOME 下伪造 ~/.codex/auth.json(0600)。
func writeCodexAuthFixture(t *testing.T, home string, accessToken string) {
	t.Helper()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	payload := map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token":      "fake-id-token",
			"access_token":  accessToken,
			"refresh_token": "fake-refresh-token",
			"account_id":    "acct_fixture",
		},
		"last_refresh": "2026-08-01T00:00:00Z",
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), data, 0o600); err != nil {
		t.Fatalf("write auth: %v", err)
	}
}

type captureModelAdapter struct {
	req    StreamRequest
	called bool
}

func (adapter *captureModelAdapter) Stream(_ context.Context, req StreamRequest, _ func(ModelEvent) error) error {
	adapter.req = req
	adapter.called = true
	return nil
}

type fakeChannelResolver struct {
	channel *legacyruntime.ResolvedChannel
}

func (resolver *fakeChannelResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	return resolver.channel, nil
}

func (resolver *fakeChannelResolver) ProviderStreamIdleTimeout(context.Context) time.Duration {
	return time.Minute
}

func localCodexTestRouter(capture *captureModelAdapter) *Router {
	return &Router{
		openai:    capture,
		anthropic: &captureModelAdapter{},
		resolver: &fakeChannelResolver{channel: &legacyruntime.ResolvedChannel{
			Provider:         "openai",
			BaseURL:          "https://chatgpt.com/backend-api/codex",
			APIKey:           "",
			CredentialSource: "local-codex",
			Model:            "gpt-5.6-luna",
			OpenAIEndpoint:   "/v1/responses",
		}},
	}
}

func TestRouterInjectsLocalCodexToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	token := fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro")
	writeCodexAuthFixture(t, home, token)
	codexauth.Load()

	capture := &captureModelAdapter{}
	router := localCodexTestRouter(capture)
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "gpt-5.6-luna"}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if !capture.called {
		t.Fatal("openai 适配器未被调用")
	}
	if capture.req.APIKey != token {
		t.Fatalf("APIKey 应注入 codexauth token,得到 %q", capture.req.APIKey)
	}
	if capture.req.CredentialSource != LocalCodexCredentialSource {
		t.Fatalf("credentialSource 未透传: %q", capture.req.CredentialSource)
	}
}

func TestRouterRejectsLocalCodexWithoutLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()

	capture := &captureModelAdapter{}
	router := localCodexTestRouter(capture)
	err := router.Stream(context.Background(), StreamRequest{ModelID: "gpt-5.6-luna"}, func(ModelEvent) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("无登录态应引导 codex login,得到 %v", err)
	}
	if capture.called {
		t.Fatal("无凭据不应发起上游调用")
	}
}

func TestAnnotateLocalCodexHTTPErrorMarksInvalidated(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeCodexAuthFixture(t, home, fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro"))
	codexauth.Load()

	upstreamErr := errors.New(`openai adapter status=401 body={"detail":"token_invalidated"}`)
	annotated := annotateLocalCodexHTTPError(401, upstreamErr)
	if !strings.Contains(annotated.Error(), "codex login") {
		t.Fatalf("401 应引导重新登录: %v", annotated)
	}
	if state := codexauth.Status(); state.Status != codexauth.StatusInvalidated {
		t.Fatalf("应标记 invalidated,得到 %s", state.Status)
	}
}

func TestAnnotateLocalCodexHTTPErrorFlagsSporadic400(t *testing.T) {
	sporadic := annotateLocalCodexHTTPError(400, errors.New("openai adapter status=400 body=internal error"))
	if !strings.Contains(sporadic.Error(), "可稍后重试") {
		t.Fatalf("无字段特征的 400 应标注偶发限流: %v", sporadic)
	}
	fieldLevel := annotateLocalCodexHTTPError(400, errors.New(`openai adapter status=400 body={"detail":"Field required: input"}`))
	if strings.Contains(fieldLevel.Error(), "可稍后重试") {
		t.Fatalf("字段级 400 不应标注偶发限流: %v", fieldLevel)
	}
}

func TestAnnotateLocalCodexHTTPError429WithParsableResetTime(t *testing.T) {
	upstreamErr := errors.New(`openai adapter status=429 body={"resets_at":"2026-08-15T10:00:00Z"}`)
	annotated := annotateLocalCodexHTTPError(429, upstreamErr)
	if !strings.Contains(annotated.Error(), "额度已用尽") {
		t.Fatalf("429 应给出额度耗尽文案: %v", annotated)
	}
	// 不依赖测试机时区,只校验解析成功走了「于…恢复」分支而非通用兜底文案。
	if !strings.Contains(annotated.Error(), "于") || !strings.Contains(annotated.Error(), "恢复") || strings.Contains(annotated.Error(), "请稍后重试") {
		t.Fatalf("应包含解析出的恢复时间提示而非通用兜底: %v", annotated)
	}
	if !strings.Contains(annotated.Error(), "resets_at") {
		t.Fatalf("原始错误体不应丢失: %v", annotated)
	}
	if !errors.Is(annotated, upstreamErr) {
		t.Fatalf("应通过 %%w 保留原始错误: %v", annotated)
	}
}

func TestAnnotateLocalCodexHTTPError429WithParsableRetryAfterSeconds(t *testing.T) {
	upstreamErr := errors.New(`openai adapter status=429 body={"retry_after":120}`)
	annotated := annotateLocalCodexHTTPError(429, upstreamErr)
	if !strings.Contains(annotated.Error(), "额度已用尽") || !strings.Contains(annotated.Error(), "后恢复") {
		t.Fatalf("应给出相对时长恢复文案: %v", annotated)
	}
}

func TestAnnotateLocalCodexHTTPError429FallsBackWhenUnparsable(t *testing.T) {
	upstreamErr := errors.New("openai adapter status=429 body=internal rate limit error")
	annotated := annotateLocalCodexHTTPError(429, upstreamErr)
	if !strings.Contains(annotated.Error(), "额度已用尽") || !strings.Contains(annotated.Error(), "请稍后重试") {
		t.Fatalf("无法解析字段时应退化为通用文案: %v", annotated)
	}
	if !strings.Contains(annotated.Error(), "internal rate limit error") {
		t.Fatalf("原始错误信息不应丢失: %v", annotated)
	}
	if !errors.Is(annotated, upstreamErr) {
		t.Fatalf("应通过 %%w 保留原始错误: %v", annotated)
	}
}

func TestBuildLocalCodexUpstreamErrorMirrorsAnnotate(t *testing.T) {
	annotated := BuildLocalCodexUpstreamError(429, []byte(`{"retry_after":60}`))
	if !strings.Contains(annotated.Error(), "额度已用尽") || !strings.Contains(annotated.Error(), "后恢复") {
		t.Fatalf("relay 路径应复用同一套 429 annotate 逻辑: %v", annotated)
	}
	sporadic := BuildLocalCodexUpstreamError(400, []byte("internal error"))
	if !strings.Contains(sporadic.Error(), "可稍后重试") {
		t.Fatalf("relay 路径应复用同一套 400 偶发限流判定: %v", sporadic)
	}
	fieldLevel := BuildLocalCodexUpstreamError(400, []byte(`{"detail":"Field required: input"}`))
	if strings.Contains(fieldLevel.Error(), "可稍后重试") {
		t.Fatalf("字段级 400 不应被标注偶发限流: %v", fieldLevel)
	}
}

func TestAcquireLocalCodexSlotLimitsConcurrency(t *testing.T) {
	releaseFirst, err := AcquireLocalCodexSlot(context.Background())
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	releaseSecond, err := AcquireLocalCodexSlot(context.Background())
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	blockedCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := AcquireLocalCodexSlot(blockedCtx); err == nil {
		t.Fatal("第三个并发应被阻塞直至超时")
	}
	releaseFirst()
	releaseFirst() // 释放幂等,不 panic、不重复归还
	releaseThird, err := AcquireLocalCodexSlot(context.Background())
	if err != nil {
		t.Fatalf("释放后应可再获取: %v", err)
	}
	releaseThird()
	releaseSecond()
}
