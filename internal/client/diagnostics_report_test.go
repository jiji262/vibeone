package client

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"cursor/internal/reqdiag"
)

func buildDiagnosticReport(t *testing.T, service *ProxyService, options DiagnosticReportOptions) DiagnosticReport {
	t.Helper()
	report, err := service.BuildDiagnosticReport(options)
	if err != nil {
		t.Fatalf("BuildDiagnosticReport: %v", err)
	}
	if report.ID == "" || report.Text == "" {
		t.Fatalf("诊断信息应有 ID 与全文: %+v", report)
	}
	return report
}

// reportSection 取出 [name] 段落的正文(到下一个段落标题为止)。
func reportSection(t *testing.T, text, name string) string {
	t.Helper()
	start := strings.Index(text, "\n["+name+"]\n")
	if start < 0 {
		t.Fatalf("诊断信息缺少 [%s] 段落:\n%s", name, text)
	}
	body := text[start+len(name)+4:]
	if next := strings.Index(body, "\n["); next >= 0 {
		body = body[:next]
	}
	return body
}

// 夹具里每一种凭据都放在它真实的存放位置(config.yaml、auth.json、otel.token、license.json、
// Cursor 账号凭据),并各写进 app.log 一行;任何一种漏出来,用户把诊断信息发给别人就等于外泄。
func TestDiagnosticReportRedactsEveryCredentialKind(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	fixture.writeDiagnosticAppLog(t)
	AttachDiagnosticsUsageHealth(diagnosticUsageHealth)(fixture.service)
	requestID := fmt.Sprintf("diag-redact-%d", time.Now().UnixNano())
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientCursor, Class: reqdiag.ClassUpstreamError,
		Status: 502, RequestID: requestID, Error: "upstream echoed lic-short-sig-GOLF-3100 back"})

	report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{ShowHosts: true})
	for _, credential := range fixture.credentials {
		if strings.Contains(report.Text, credential.value) {
			t.Errorf("凭据 %s 漏进了诊断信息", credential.kind)
		}
	}
	if !strings.Contains(report.Text, diagnosticPlainMarker) {
		t.Errorf("普通文本被打碎(空串或过短秘密参与了替换):\n%s", reportSection(t, report.Text, "app.log"))
	}
	if !strings.Contains(report.Text, requestID) || !strings.Contains(report.Text, "agent failed using [REDACTED]") {
		t.Errorf("最近失败与用量 lastError 都应在诊断信息里且已脱敏:\n%s", report.Text)
	}
}

// 配置形态只列结构:apiKey 一律不输出(而不是输出后再靠脱敏遮住),地址默认整段隐藏,
// 勾掉「隐藏地址」后也只给 host,不给路径。
func TestDiagnosticReportExcludesApiKeyAndHidesHostByDefault(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	writeDiagnosticLogLines(t, fixture.logsRoot, []string{"2026/10/08 12:00:00 [INFO] started"})
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientClaudeCode, Class: reqdiag.ClassOverloaded,
		Status: 529, RequestID: "diag-host-hidden", UpstreamHost: diagnosticSecretHost})

	hidden := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
	config := reportSection(t, hidden.Text, "config")
	for _, want := range []string{
		"providers: 3", "id=prov-alpha type=openai credential=apiKey host=hidden models=2 enabled=1",
		"endpoints=/v1/chat/completions,/v1/responses", "customHeaders=1", "id=prov-local type=openai credential=local-codex",
		"claude-code enabled=true primary=prov-anthropic haiku=prov-anthropic sonnet=prov-anthropic",
	} {
		if !strings.Contains(config, want) {
			t.Errorf("配置形态缺少 %q:\n%s", want, config)
		}
	}
	if strings.Contains(config, "[REDACTED]") || strings.Contains(config, "prov-key-") {
		t.Errorf("配置形态不应输出 apiKey(哪怕是遮住后的):\n%s", config)
	}
	if strings.Contains(hidden.Text, diagnosticSecretHost) {
		t.Errorf("默认应隐藏上游地址:\n%s", hidden.Text)
	}

	shown := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{ShowHosts: true})
	if !strings.Contains(shown.Text, "host="+diagnosticSecretHost) || strings.Contains(shown.Text, diagnosticSecretPath) {
		t.Errorf("显示地址时只给 host、不给路径:\n%s", reportSection(t, shown.Text, "config"))
	}
	if strings.Contains(shown.Text, "prov-key-") {
		t.Errorf("显示地址时同样不能有 apiKey")
	}
}

// app.log 可能早就记下了未脱敏的上游错误体,所以末尾每一行都要过脱敏器;只取最后 300 行,超长行截断。
func TestDiagnosticReportTailsAppLogThroughRedactor(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	lines := make([]string, 0, 350)
	for index := 1; index <= 350; index++ {
		lines = append(lines, fmt.Sprintf("line-%04d ordinary text", index))
	}
	lines[9] = "line-0010 only-before-window-QUEBEC"
	lines[299] = "line-0300 " + strings.Repeat("x", 5000)
	lines[348] = "line-0349 provider said prov-key-ALPHA-1234567"
	lines[349] = "line-0350 Authorization: Bearer tail-bearer-PAPA-4455"
	writeDiagnosticLogLines(t, fixture.logsRoot, lines)

	log := reportSection(t, buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{}).Text, "app.log")
	if strings.Contains(log, "line-0050 ") || strings.Contains(log, "QUEBEC") || !strings.Contains(log, "line-0051 ") {
		t.Fatalf("只应包含最后 300 行:\n%s", log[:200])
	}
	if strings.Index(log, "line-0051 ") > strings.Index(log, "line-0350 ") {
		t.Fatal("日志行应保持原有顺序")
	}
	if strings.Contains(log, "prov-key-ALPHA") || strings.Contains(log, "tail-bearer-PAPA") {
		t.Fatalf("日志尾部必须过脱敏器:\n%s", log[len(log)-300:])
	}
	for _, line := range strings.Split(log, "\n") {
		if strings.HasPrefix(line, "line-0300 ") && utf8.RuneCountInString(line) > diagnosticLineMaxRunes+1 {
			t.Fatalf("超长日志行应截断到 %d 字: %d", diagnosticLineMaxRunes, utf8.RuneCountInString(line))
		}
	}
}

// 用户在系统保存框里点了取消:不写任何文件,也不报错。
func TestSaveDiagnosticReportCancelledWritesNothing(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
	saveDir := t.TempDir()
	var asked []string
	usePromptSavePath(t, func(request saveDialogRequest) (string, error) {
		asked = append(asked, request.Filename)
		return "", nil
	})
	path, err := fixture.service.SaveDiagnosticReport(DiagnosticReportSaveOptions{ReportID: report.ID})
	if err != nil || path != "" {
		t.Fatalf("取消保存应返回空路径且不报错: path=%q err=%v", path, err)
	}
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "vibeone-diagnostics-") || !strings.HasSuffix(asked[0], ".txt") {
		t.Fatalf("应弹一次保存框并给出默认文件名: %q", asked)
	}
	for _, dir := range []string{saveDir, fixture.logsRoot} {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "vibeone-diagnostics-") {
				t.Fatalf("取消后不应写出任何文件: %s", filepath.Join(dir, entry.Name()))
			}
		}
	}
}

// 另存的内容必须与预览的那一份逐字节一致(期间新写入 app.log 的行不能混进来),权限 0600。
func TestSaveDiagnosticReportWritesPreviewedText(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	writeDiagnosticLogLines(t, fixture.logsRoot, []string{"line-before-preview"})
	report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
	writeDiagnosticLogLines(t, fixture.logsRoot, []string{"line-after-preview"})
	target := filepath.Join(t.TempDir(), "diag.txt")
	usePromptSavePath(t, func(saveDialogRequest) (string, error) { return target, nil })

	path, err := fixture.service.SaveDiagnosticReport(DiagnosticReportSaveOptions{ReportID: report.ID})
	if err != nil || path != target {
		t.Fatalf("SaveDiagnosticReport: path=%q err=%v", path, err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != report.Text {
		t.Fatalf("另存内容应与预览一致: err=%v", err)
	}
	if info, _ := os.Stat(target); info.Mode().Perm() != 0o600 {
		t.Fatalf("诊断信息文件权限应为 0600: %v", info.Mode().Perm())
	}
}

// 没有预览过(或已被新预览取代)的 ID 不弹保存框:保存的只能是用户看过的那一份。
func TestSaveDiagnosticReportRejectsUnpreviewedReport(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	first := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
	buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{ShowHosts: true})
	usePromptSavePath(t, func(saveDialogRequest) (string, error) {
		t.Fatal("未预览的诊断信息不应弹保存框")
		return "", nil
	})
	for _, id := range []string{"", "unknown", first.ID} {
		if _, err := fixture.service.SaveDiagnosticReport(DiagnosticReportSaveOptions{ReportID: id}); err == nil {
			t.Fatalf("ID %q 应被拒绝", id)
		}
	}
}

// 各段落齐全:版本与系统、服务与端口、用量 lastError、Cursor 证书状态;用量服务没接上时如实写明。
func TestDiagnosticReportListsRuntimeSections(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
	for _, section := range []string{"app", "service", "config", "recent failures", "usage", "cursor certificate", "app.log"} {
		reportSection(t, report.Text, section)
	}
	if !strings.Contains(reportSection(t, report.Text, "app"), "os: ") {
		t.Errorf("应写明系统与架构")
	}
	if !strings.Contains(reportSection(t, report.Text, "service"), "relay: running=false") {
		t.Errorf("应写明中继运行态:\n%s", reportSection(t, report.Text, "service"))
	}
	if !strings.Contains(reportSection(t, report.Text, "usage"), "unavailable") {
		t.Errorf("没接用量服务时应写明不可用")
	}
	if !strings.Contains(reportSection(t, report.Text, "cursor certificate"), "state=") {
		t.Errorf("应写明 Cursor 证书状态")
	}
	if !strings.Contains(reportSection(t, report.Text, "app.log"), "not found") {
		t.Errorf("app.log 不存在时应如实写明")
	}
}
