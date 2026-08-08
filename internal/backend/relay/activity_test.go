package relay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	modeladapter "cursor/internal/backend/agent/model"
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

// TestRelayForwardMarksProviderActivity 验证转发路径的汇合点(forward)在真正
// 转发给上游时,登记了渠道级活跃度(modeladapter.ProviderActivityUnix),供
// 「模型接入」页本机账号卡片展示最近调用时间。用 startUnix 而非「初始应为 0」
// 断言,避免与包内其它测试共享的全局登记表产生跨用例污染。
func TestRelayForwardMarksProviderActivity(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1"}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	startUnix := time.Now().Unix()
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := modeladapter.ProviderActivityUnix(serverconfig.CredentialSourceLocalCodex); got < startUnix {
		t.Fatalf("转发后应登记渠道活跃度,得到 %d,测试开始于 %d", got, startUnix)
	}
}
