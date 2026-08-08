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

func bindCodexFixture(t *testing.T, upstreamURL string, endpoint string) *Host {
	t.Helper()
	manager := newTestManager(t, nil)
	cfg := manager.Current()
	cfg.Providers = []serverconfig.ProviderConfig{{
		DisplayName: "FakeOpenAI",
		Type:        "openai",
		BaseURL:     upstreamURL,
		APIKey:      "sk-openai",
		Models: []serverconfig.ProviderModelConfig{
			{ModelID: "gpt-5.3", Enabled: true, ReasoningEffort: "high", OpenAIEndpoint: endpoint},
		},
	}}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save providers: %v", err)
	}
	saved.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientCodex: {Enabled: true, PrimaryProviderID: saved.Providers[0].ID, ReasoningEffort: "high"},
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

func TestCodexResponsesPassthrough(t *testing.T) {
	var gotModel, gotAuthorization, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		gotModel, _ = payload["model"].(string)
		gotAuthorization = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"id":"resp_1"}`))
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/responses")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotModel != "gpt-5.3" {
		t.Fatalf("model 应重写为真实 ID,得到 %q", gotModel)
	}
	if gotAuthorization != "Bearer sk-openai" {
		t.Fatalf("Authorization = %q", gotAuthorization)
	}
	if gotPath != "/v1/responses" {
		t.Fatalf("上游路径 = %q", gotPath)
	}
}

func TestCodexShapeMismatchReturns503(t *testing.T) {
	// 渠道 chat 形态 + 请求 responses 形态自 Plan 3 起走转换,不再 503;
	// 本用例仅守住反向(chat 请求→responses 渠道)的显式降级。
	host := bindCodexFixture(t, "https://example.invalid", "/v1/responses")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/chat/completions",
		strings.NewReader(`{"model":"cursorhub-main"}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("形态不匹配应 503,得到 %d", recorder.Code)
	}
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || payload.Error.Message == "" {
		t.Fatalf("错误应为 OpenAI 结构: %s", recorder.Body.String())
	}
}

func TestCodexBaseURLWithVersion(t *testing.T) {
	// BaseURL 已带 /v1,请求端点也是 /v1/* → 应正确处理,不重复。
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"id":"resp_1"}`))
	}))
	defer upstream.Close()

	// 构造 BaseURL=".../v1" 的配置
	host := bindCodexFixture(t, upstream.URL+"/v1", "/v1/responses")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotPath != "/v1/responses" {
		t.Fatalf("上游路径应为 /v1/responses,得到 %q", gotPath)
	}
}
