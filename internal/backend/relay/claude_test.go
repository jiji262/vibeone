package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// bindClaudeFixture 构造:统一池 1 个 anthropic Provider + claude-code 启用绑定,
// BaseURL 指向传入的假上游。
func bindClaudeFixture(t *testing.T, upstreamURL string) *Host {
	t.Helper()
	manager := newTestManager(t, nil)
	cfg := manager.Current()
	cfg.Providers = []serverconfig.ProviderConfig{{
		DisplayName: "Fake",
		Type:        "anthropic",
		BaseURL:     upstreamURL,
		APIKey:      "sk-upstream",
		Models: []serverconfig.ProviderModelConfig{
			{ModelID: "claude-sonnet-4-6", Enabled: true},
			{ModelID: "claude-haiku-4-5", Enabled: true},
		},
	}}
	cfg.Clients = map[string]serverconfig.ClientBindingConfig{}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save providers: %v", err)
	}
	saved.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientClaudeCode: {Enabled: true, PrimaryProviderID: saved.Providers[0].ID},
	}
	if _, err := manager.Save(context.Background(), saved); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	host, err := NewHost(manager)
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	return host
}

func TestClaudeRewritesAliasAndInjectsAuth(t *testing.T) {
	var gotModel, gotAPIKey, gotAuthorization, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		gotModel, _ = payload["model"].(string)
		gotAPIKey = r.Header.Get("x-api-key")
		gotAuthorization = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1"}`))
	}))
	defer upstream.Close()

	host := bindClaudeFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-haiku","max_tokens":100,"messages":[]}`))
	request.Header.Set("Authorization", "Bearer cursorhub-relay") // 客户端占位 key 必须被剥离
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotModel != "claude-haiku-4-5" {
		t.Fatalf("model 应重写为真实 ID,得到 %q", gotModel)
	}
	if gotAPIKey != "sk-upstream" || gotAuthorization != "Bearer sk-upstream" {
		t.Fatalf("鉴权头注入错误: x-api-key=%q authorization=%q", gotAPIKey, gotAuthorization)
	}
	if gotPath != "/v1/messages" {
		t.Fatalf("上游路径 = %q", gotPath)
	}
}

func TestClaudeStreamsSSE(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte("event: message_start\ndata: {}\n\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("event: message_stop\ndata: {}\n\n"))
		flusher.Flush()
	}))
	defer upstream.Close()

	host := bindClaudeFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-sonnet","stream":true,"messages":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "message_stop") {
		t.Fatalf("SSE 未透传完整: %q", recorder.Body.String())
	}
	if recorder.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("Content-Type = %q", recorder.Header().Get("Content-Type"))
	}
}

func TestClaudeDisabledBindingReturns503(t *testing.T) {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-sonnet"}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("未启用接管应 503,得到 %d", recorder.Code)
	}
	var payload struct {
		Type  string `json:"type"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || payload.Type != "error" {
		t.Fatalf("错误应为 Anthropic 结构: %s", recorder.Body.String())
	}
}
