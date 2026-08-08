package relay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
)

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

// bindLocalCodexFixture 构造:本机 Codex 账号 Provider + codex 客户端启用绑定,
// 并把私有端点根覆写到假上游。
func bindLocalCodexFixture(t *testing.T, upstreamURL string) *Host {
	t.Helper()
	manager := newTestManager(t, nil)
	cfg := manager.Current()
	cfg.Providers = []serverconfig.ProviderConfig{{
		DisplayName:      "本机 Codex 账号",
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		APIKey:           "",
		CredentialSource: serverconfig.CredentialSourceLocalCodex,
		Models: []serverconfig.ProviderModelConfig{
			{ModelID: "gpt-5.6-luna", Enabled: true, OpenAIEndpoint: "/v1/responses"},
		},
	}}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save provider: %v", err)
	}
	saved.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientCodex: {Enabled: true, PrimaryProviderID: saved.Providers[0].ID},
	}
	if _, err := manager.Save(context.Background(), saved); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	host, err := NewHost(manager)
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	localCodexAPIRootOverride = upstreamURL
	t.Cleanup(func() { localCodexAPIRootOverride = "" })
	return host
}

func loginLocalCodexFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	token := fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro")
	writeCodexAuthFixture(t, home, token)
	codexauth.Load()
	return token
}

func TestCodexLocalAccountInjectsTokenAndSanitizes(t *testing.T) {
	token := loginLocalCodexFixture(t)
	var gotAuth, gotPath string
	var gotBody map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1"}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","temperature":0.7,"store":true,"input":[{"role":"system","content":"x"}]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("鉴权头应注入 codexauth token,得到 %q", gotAuth)
	}
	if gotPath != "/responses" {
		t.Fatalf("上游路径 = %q", gotPath)
	}
	if gotBody["model"] != "gpt-5.6-luna" {
		t.Fatalf("model 应重写为真实 ID,得到 %v", gotBody["model"])
	}
	if _, exists := gotBody["temperature"]; exists {
		t.Fatal("temperature 应被裁剪")
	}
	if gotBody["store"] != false || gotBody["stream"] != true {
		t.Fatalf("store/stream 未强制覆写: %#v", gotBody)
	}
	input := gotBody["input"].([]any)
	if role := input[0].(map[string]any)["role"]; role != "developer" {
		t.Fatalf("system 应改写为 developer,得到 %v", role)
	}
}

func TestCodexLocalAccountWithoutLoginReturns503(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()
	host := bindLocalCodexFixture(t, "http://127.0.0.1:0")
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "codex login") {
		t.Fatalf("无登录态应 503 并引导 codex login: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestCodexLocalAccount401MarksInvalidated(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"token_invalidated"}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("401 应透传给客户端,得到 %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "token_invalidated") {
		t.Fatalf("错误体应透传: %s", recorder.Body.String())
	}
	if state := codexauth.Status(); state.Status != codexauth.StatusInvalidated {
		t.Fatalf("应标记 invalidated,得到 %s", state.Status)
	}
}

func TestCodexLocalAccount429AnnotatesQuotaExhausted(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"retry_after":120}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("429 应原状态码转发,得到 %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "额度已用尽") || !strings.Contains(recorder.Body.String(), "后恢复") {
		t.Fatalf("应给出中文额度耗尽 + 恢复时长提示: %s", recorder.Body.String())
	}
}

func TestCodexLocalAccount400AnnotatesSporadicRetry(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"internal error"}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("400 应原状态码转发,得到 %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "可稍后重试") {
		t.Fatalf("偶发 400 应标注可稍后重试: %s", recorder.Body.String())
	}
}

func TestCodexLocalAccount400KeepsFieldLevelWithoutRetryHint(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"Field required: input"}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("400 应原状态码转发,得到 %d", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), "可稍后重试") {
		t.Fatalf("字段级 400 不应标注偶发限流: %s", recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "Field required") {
		t.Fatalf("原始错误信息不应丢失: %s", recorder.Body.String())
	}
}

func TestCodexLocalAccountRejectsChatCompletionsShape(t *testing.T) {
	loginLocalCodexFixture(t)
	host := bindLocalCodexFixture(t, "http://127.0.0.1:0")
	request := httptest.NewRequest(http.MethodPost, "/codex/chat/completions",
		strings.NewReader(`{"model":"cursorhub-main","messages":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("chat/completions 形态应明确拒绝,得到 %d %s", recorder.Code, recorder.Body.String())
	}
}
