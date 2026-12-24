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
	"cursor/internal/usage"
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

// 配置形态只列结构:apiKey 一律不输出(而不是输出后再靠脱敏遮住);地址默认隐藏,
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
		"endpoints=/v1/chat/completions,/v1/responses", "modelsHost=hidden customHeaders=2",
		"id=prov-local type=openai credential=local-codex",
		"claude-code enabled=true primary=prov-anthropic haiku=prov-anthropic sonnet=prov-anthropic",
	} {
		if !strings.Contains(config, want) {
			t.Errorf("配置形态缺少 %q:\n%s", want, config)
		}
	}
	if strings.Contains(config, "[REDACTED]") || strings.Contains(config, "prov-key-") {
		t.Errorf("配置形态不应输出 apiKey(哪怕是遮住后的):\n%s", config)
	}
	if strings.Contains(hidden.Text, diagnosticSecretHost) || strings.Contains(hidden.Text, diagnosticModelsHost) {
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

// 「隐藏上游地址」不只是把 host= 字段写成 hidden:同一个 host 还嵌在错误原文里(连不上上游时的
// URL 与 DNS 报错)、服务与用量的 lastError 里、app.log 里。已知的 host(渠道地址、获取模型列表地址、
// 最近失败的上游 host)在全文里都要换掉,不分大小写;截断边界上的 host 也不能留下前缀;
// 换 host 不能让凭据的精确替换失效。
func TestDiagnosticReportHidesKnownHostsInFreeText(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	fixture.service.lastError = `启动失败: Get "https://` + diagnosticSecretHost + `/v1/models": EOF`
	AttachDiagnosticsUsageHealth(func() (usage.Health, error) {
		return usage.Health{Agent: usage.AgentHealth{LastError: "price fetch via https://" + diagnosticModelsHost + "/v1/models failed"}}, nil
	})(fixture.service)
	writeDiagnosticLogLines(t, fixture.logsRoot, []string{
		"2026/10/08 12:00:00 [INFO] " + diagnosticPlainMarker,
		"2026/10/08 12:00:01 [ERROR] dial tcp: lookup " + strings.ToUpper(diagnosticSecretHost) + ": no such host",
		"2026/10/08 12:00:02 [ERROR] upstream rejected " + diagnosticSecretHost + ":hdr-pass-ROMEO-31",
		// host 正好跨过每行 2000 字的截断边界:先截断再换 host 会留下 "api.secre…"。
		strings.Repeat("z", diagnosticLineMaxRunes-10) + " " + diagnosticSecretHost,
	})
	connectError := `VibeOne：连不上上游，域名解析失败（Post "https://` + diagnosticSummaryHost + `:8443/v1/messages": dial tcp: lookup ` +
		diagnosticSummaryHost + `: no such host）`
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientClaudeCode, Class: reqdiag.ClassConnectFailed, Status: 502,
		RequestID: "diag-host-in-error", UpstreamHost: diagnosticSummaryHost + ":8443", Error: connectError})
	// host 正好跨过错误摘要的 200 字截断边界:先截断再换 host 会留下 "corp-gw.s…"。
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientCodex, Class: reqdiag.ClassConnectFailed, Status: 502,
		RequestID: "diag-host-at-cut", UpstreamHost: diagnosticSummaryHost, Error: strings.Repeat("y", 190) + " " + diagnosticSummaryHost})
	// %q 把零宽空格转义成 \u200b,末尾的 b 紧挨 host 会让边界判断失效:加引号之前就要换 host。
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientCursor, Class: reqdiag.ClassConnectFailed, Status: 502,
		RequestID: "diag-host-escaped", UpstreamHost: diagnosticSummaryHost, Error: "upstream said \u200b" + diagnosticSummaryHost})

	hidden := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{}).Text
	lower := strings.ToLower(hidden)
	for _, host := range []string{diagnosticSecretHost, diagnosticModelsHost, diagnosticSummaryHost, "corp-gw.s", "api.secre"} {
		if strings.Contains(lower, host) {
			t.Errorf("隐藏地址时全文不应出现 %q:\n%s", host, hidden)
		}
	}
	for _, want := range []string{"lookup [host]: no such host", "https://[host]:8443/v1/messages", diagnosticPlainMarker} {
		if !strings.Contains(hidden, want) {
			t.Errorf("host 应就地换成 [host],其余文本原样保留,缺少 %q:\n%s", want, hidden)
		}
	}
	if strings.Contains(hidden, "hdr-pass-ROMEO") {
		t.Errorf("嵌着 host 的凭据必须先整段脱敏:\n%s", reportSection(t, hidden, "app.log"))
	}

	shown := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{ShowHosts: true}).Text
	if !strings.Contains(shown, "lookup "+diagnosticSummaryHost+": no such host") || strings.Contains(shown, "[host]") {
		t.Errorf("显示地址时错误原文里的 host 保持原样:\n%s", reportSection(t, shown, "recent failures"))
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

// 失败之后才轮换或删除的 Key:最近失败里由 reqdiag 记住的旧秘密遮住,app.log 尾部里 C14 sink 之外
// 记下的同一个旧值也必须遮住,否则同一份诊断信息里一处遮了一处没遮。
func TestDiagnosticReportRedactsRotatedSecretsInAppLog(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	const rotated = "rotated-key-SIERRA-6060"
	writeDiagnosticLogLines(t, fixture.logsRoot, []string{"provider call failed with " + rotated})
	recorder := reqdiag.NewRecorder()
	recorder.SetSecretSource(func() []string { return []string{rotated} })
	_ = recorder.Recent(reqdiag.ClientCodex)
	recorder.SetSecretSource(func() []string { return nil })

	report, err := fixture.service.buildDiagnosticReport(DiagnosticReportOptions{}, recorder)
	if err != nil {
		t.Fatalf("buildDiagnosticReport: %v", err)
	}
	if log := reportSection(t, report.Text, "app.log"); strings.Contains(log, rotated) || !strings.Contains(log, "provider call failed with [REDACTED]") {
		t.Fatalf("轮换前的旧 Key 必须在日志尾部遮住:\n%s", log)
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

// 各段落齐全:版本与系统、服务与端口、用量 lastError、Grok Build 证书状态;用量服务没接上时如实写明。
func TestDiagnosticReportListsRuntimeSections(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
	for _, section := range []string{"app", "service", "config", "recent failures", "usage", "Grok Build certificate", "app.log"} {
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
	if !strings.Contains(reportSection(t, report.Text, "recent failures"), "Grok Build: ") {
		t.Errorf("诊断概览应使用工具的显示名称")
	}
	if !strings.Contains(reportSection(t, report.Text, "Grok Build certificate"), "state=") {
		t.Errorf("应写明 Grok Build 证书状态")
	}
	if !strings.Contains(reportSection(t, report.Text, "app.log"), "not found") {
		t.Errorf("app.log 不存在时应如实写明")
	}
}

// 日志目录未知(零值 ProxyService)时不能回退成当前目录下的 app.log:那是别人的文件。
func TestDiagnosticReportWithoutLogsRootSkipsWorkingDirectory(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	fixture.service.logsRoot = ""
	cwd := t.TempDir()
	writeDiagnosticLogLines(t, cwd, []string{"cwd-app-log-marker"})
	t.Chdir(cwd)

	log := reportSection(t, buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{}).Text, "app.log")
	if strings.Contains(log, "cwd-app-log-marker") || !strings.Contains(log, "not found") {
		t.Fatalf("日志目录未知时应如实写 not found,不读当前目录:\n%s", log)
	}
}
