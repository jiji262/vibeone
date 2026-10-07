package relay

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"cursor/internal/reqdiag"
)

// 路径与 request_id 由客户端控制:路径里编码的换行不得在 app.log 伪造出第二行,
// 超长 request_id 不得原样进环形缓冲与 requests.log。
func TestRelaySummaryClientFieldsCannotInjectOrBloat(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "requests.log")
	diag, appLog := reqdiag.NewRecorder(), &appLogCapture{}
	if err := diag.StartSink(reqdiag.SinkOptions{Path: logPath, AppLog: appLog.write}); err != nil {
		t.Fatalf("start sink: %v", err)
	}
	t.Cleanup(diag.StopSink)
	host := bindClaudeFixture(t, closedUpstreamURL(t))
	host.diag = diag
	request := postRelay("/claude/v1/messages/x%0A2026-10-07%20ERR%20forged-line",
		strings.NewReader(`{"model":"vibeone-sonnet","messages":[]}`))
	request.Header.Set("Request-Id", strings.Repeat("i", 1<<20))
	serveRelay(host, request)

	fileText, _ := waitForDiagOutput(t, logPath, appLog, 1)
	appLog.mu.Lock()
	lines := append([]string(nil), appLog.lines...)
	appLog.mu.Unlock()
	if len(lines) != 1 || strings.ContainsAny(lines[0], "\r\n") {
		t.Fatalf("一次失败只能写一行 app.log,不得含原样换行: %q", lines)
	}
	if strings.Count(strings.TrimSuffix(fileText, "\n"), "\n") != 0 || len(fileText) > 64<<10 {
		t.Fatalf("requests.log 应是一行且不随 request_id 膨胀: %d 字节", len(fileText))
	}
	got := diag.Recent(reqdiag.ClientClaudeCode)
	if len(got) != 1 || strings.ContainsAny(got[0].Route, "\r\n") ||
		utf8.RuneCountInString(got[0].RequestID) > 300 {
		t.Fatalf("环形缓冲里的外来字段应清理并限长: %d 条 route=%q requestId=%d 字",
			len(got), got[0].Route, utf8.RuneCountInString(got[0].RequestID))
	}
}
