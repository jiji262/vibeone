package client

import (
	"strings"
	"testing"
)

// diagnosticOrdinaryLines 必须原样留在诊断信息里:新增的形态规则不能误伤散文、模型 ID、路径与不带凭据的 URL。
var diagnosticOrdinaryLines = []string{
	"the api key is invalid; check the api-key header and API_KEY docs",
	"Basic plan quota exceeded; basic auth is disabled",
	"model claude-sonnet-4-5 / gpt-5.3-codex / models/gemini-2.5-pro:generateContent not found",
	"open /Users/alice/project/main.go:12: no such file",
	`Post "https://api.example.test/v1/chat/completions": EOF`,
	"wss://api.example.test/v1/responses closed by peer",
	"https://example.test/pkg@v1.2.3/x mailto:alice@example.test",
}

// 反例:普通文本经诊断信息的脱敏器(全部精确来源 + 形态规则)后一个字节都不改。
func TestDiagnosticReportKeepsOrdinaryText(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	writeDiagnosticLogLines(t, fixture.logsRoot, diagnosticOrdinaryLines)
	log := reportSection(t, buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{ShowHosts: true}).Text, "app.log")
	for _, line := range diagnosticOrdinaryLines {
		if !strings.Contains(log, line) {
			t.Errorf("普通文本被改写,缺少 %q:\n%s", line, log)
		}
	}
}
