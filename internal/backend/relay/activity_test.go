package relay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestRelayMarksClientActivity(t *testing.T) {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	if got := host.LastRequestUnix(serverconfig.ClientClaudeCode); got != 0 {
		t.Fatalf("初始活跃时间应为 0,得到 %d", got)
	}
	// 未启用接管会得到 503,但活跃度必须在解析之前记录:
	// 界面要展示「有请求打进来但配置坏了」这一事实。
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages", strings.NewReader(`{}`))
	host.mux.ServeHTTP(httptest.NewRecorder(), request)
	if got := host.LastRequestUnix(serverconfig.ClientClaudeCode); got == 0 {
		t.Fatal("handleClaude 应记录活跃时间")
	}
	if got := host.LastRequestUnix(serverconfig.ClientCodex); got != 0 {
		t.Fatalf("codex 未收请求不应有活跃时间,得到 %d", got)
	}
	request = httptest.NewRequest(http.MethodPost, "/codex/v1/responses", strings.NewReader(`{}`))
	host.mux.ServeHTTP(httptest.NewRecorder(), request)
	if got := host.LastRequestUnix(serverconfig.ClientCodex); got == 0 {
		t.Fatal("handleCodex 应记录活跃时间")
	}
}
