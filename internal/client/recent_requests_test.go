package client

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

func TestGetRecentRequestSummariesReadsProcessRecorder(t *testing.T) {
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientCursor, Class: reqdiag.ClassUpstreamError,
		Status: 502, RequestID: "recent-requests-test-unique"})
	service := &ProxyService{}
	found := false
	for _, item := range service.GetRecentRequestSummaries(" cursor ") {
		found = found || item.RequestID == "recent-requests-test-unique"
	}
	if !found {
		t.Fatal("应能读到进程级 Recorder 里的最近失败")
	}
	if unknown := service.GetRecentRequestSummaries("unknown-client"); unknown == nil || len(unknown) != 0 {
		t.Fatalf("未知客户端返回空切片: %#v", unknown)
	}
}

// 本机 Codex 渠道 apiKey 恒为空:脱敏名单里的空串不得把摘要打碎。
func TestRequestDiagnosticSecretsSkipLocalCodexEmptyKey(t *testing.T) {
	cfg := serverconfig.Config{Providers: []serverconfig.ProviderConfig{
		{DisplayName: "本机 Codex 账号", APIKey: "", CredentialSource: serverconfig.CredentialSourceLocalCodex},
		{DisplayName: "第三方", APIKey: "real-provider-key-123", CustomHeadersEnabled: true,
			CustomHeadersJSON: `{"X-Team-Token":"custom-header-secret"}`},
	}}
	redactor := reqdiag.NewRedactor(requestDiagnosticSecrets(cfg, "")...)
	if got := redactor.Redact("普通文本 abc"); got != "普通文本 abc" {
		t.Fatalf("空秘密把摘要打碎: %q", got)
	}
	got := redactor.Redact("key real-provider-key-123 header custom-header-secret")
	if got != "key [REDACTED] header [REDACTED]" {
		t.Fatalf("配置里的 apiKey 与自定义头取值都要脱敏: %q", got)
	}
}

func TestStartRequestDiagnosticsWritesRequestsLogAndThrottledAppLog(t *testing.T) {
	logsRoot := t.TempDir()
	recorder := reqdiag.NewRecorder()
	var mu sync.Mutex
	var appLines []string
	service := &ProxyService{logsRoot: logsRoot}
	service.startRequestDiagnosticsWith(recorder, func(line string) {
		mu.Lock()
		defer mu.Unlock()
		appLines = append(appLines, line)
	})
	t.Cleanup(recorder.StopSink)
	recorder.Record(reqdiag.Summary{Client: reqdiag.ClientCodex, Class: reqdiag.ClassOK, Status: 200})
	recorder.Record(reqdiag.Summary{Client: reqdiag.ClientCodex, Class: reqdiag.ClassRateLimited, Status: 429})
	path := filepath.Join(logsRoot, requestsLogFileName)
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(path)
		mu.Lock()
		lines := len(appLines)
		mu.Unlock()
		if strings.Count(string(data), "\n") == 2 && lines == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("requests.log 应有 2 行、app.log 只记 1 行失败: %q %d", data, lines)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
