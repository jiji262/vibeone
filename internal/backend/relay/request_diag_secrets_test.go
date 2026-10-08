package relay

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

// bindCodexKeyFixture 与 bindCodexFixture 相同,只是 apiKey 可指定(用不带 sk- 前缀的值
// 证明脱敏靠精确替换而不是碰巧命中令牌形态)。
func bindCodexKeyFixture(t *testing.T, upstreamURL string, apiKey string) *Host {
	t.Helper()
	manager := newTestManager(t, nil)
	cfg := manager.Current()
	cfg.Providers = []serverconfig.ProviderConfig{{
		DisplayName: "KeyedOpenAI", Type: "openai", BaseURL: upstreamURL, APIKey: apiKey,
		Models: []serverconfig.ProviderModelConfig{{ModelID: "gpt-5.3", Enabled: true, OpenAIEndpoint: "/v1/chat/completions"}},
	}}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save providers: %v", err)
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
	return host
}

func jsonErrorUpstream(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

type appLogCapture struct {
	mu    sync.Mutex
	lines []string
}

func (capture *appLogCapture) write(line string) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	capture.lines = append(capture.lines, line)
}

func (capture *appLogCapture) text() (string, int) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return strings.Join(capture.lines, "\n"), len(capture.lines)
}

func TestRelaySummaryNeverContainsSecrets(t *testing.T) {
	const apiKey, placeholder, querySecret = "provider-key-0123456789", "vibeone-relay-placeholder", "query-secret-value"
	token := loginLocalCodexFixture(t)
	logPath := filepath.Join(t.TempDir(), "requests.log")
	diag, appLog := reqdiag.NewRecorder(), &appLogCapture{}
	if err := diag.StartSink(reqdiag.SinkOptions{Path: logPath, AppLog: appLog.write}); err != nil {
		t.Fatalf("start sink: %v", err)
	}
	t.Cleanup(diag.StopSink)

	echo := jsonErrorUpstream(t, http.StatusUnauthorized,
		`{"error":{"message":"Incorrect API key provided: `+apiKey+` (Bearer `+apiKey+`)","type":"invalid_request_error"}}`)
	converted := bindCodexKeyFixture(t, echo.URL, apiKey)
	converted.diag = diag
	request := postRelay("/codex/v1/responses", strings.NewReader(`{"model":"vibeone-main","input":"hi"}`))
	request.Header.Set("Authorization", "Bearer "+placeholder)
	serveRelay(converted, request)

	closed := bindClaudeFixture(t, closedUpstreamURL(t))
	closed.diag = diag
	request = postRelay("/claude/v1/messages?beta=true&key="+querySecret, strings.NewReader(`{"model":"vibeone-sonnet","messages":[]}`))
	request.Header.Set("X-Api-Key", placeholder)
	serveRelay(closed, request)

	quota := jsonErrorUpstream(t, http.StatusTooManyRequests,
		`{"error":{"type":"usage_limit_reached","message":"token `+token+` exhausted"}}`)
	local := bindLocalCodexFixture(t, quota.URL)
	local.diag = diag
	serveRelay(local, postRelay("/codex/responses", strings.NewReader(`{"model":"vibeone-main","input":"hi"}`)))

	fileText, appText := waitForDiagOutput(t, logPath, appLog, 3)
	for _, secret := range []string{apiKey, placeholder, querySecret, token} {
		if strings.Contains(fileText, secret) || strings.Contains(appText, secret) {
			t.Fatalf("诊断输出泄露秘密 %q:\nrequests.log=%s\napp.log=%s", secret, fileText, appText)
		}
	}
	// 本机 Codex 渠道 apiKey 为空:空秘密不得把摘要打碎成乱码。
	if !strings.Contains(fileText, "本机 Codex 账号额度已用尽") {
		t.Fatalf("空 apiKey 的渠道摘要被打碎:\n%s", fileText)
	}
}

func waitForDiagOutput(t *testing.T, logPath string, appLog *appLogCapture, want int) (string, string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(logPath)
		appText, appLines := appLog.text()
		if strings.Count(string(data), "\n") >= want && appLines >= want {
			return string(data), appText
		}
		if time.Now().After(deadline) {
			t.Fatalf("诊断输出未落地: requests.log=%q app.log=%q", data, appText)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
