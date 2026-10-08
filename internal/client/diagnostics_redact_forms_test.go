package client

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"cursor/internal/reqdiag"
)

// diagnosticCutLeftoverMin 是夹具要求截断处至少留下的秘密前缀字节数:太短的前缀证明不了截断处的规则生效。
const diagnosticCutLeftoverMin = 8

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

// 只有诊断信息认得的秘密(OTel 令牌、授权凭据、Cursor 令牌)会在别处先被截断:外来字段在记录时截到 256 字,
// app.log 失败行的 error 由 sink 截到 200 字。截断处只剩前缀,精确替换对不上,诊断信息要把这段前缀也遮住。
func TestDiagnosticReportRedactsSecretPrefixesAtCuts(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	var lines, leftovers []string
	for _, secret := range []string{"cursor-access-HOTEL-1122", "lic-long-sig-ECHO-8642"} {
		// sink 不认得这两种秘密:失败行的 error 是 Redact(先脱敏、后截到 200 字)之后的 %q。
		sinkError := reqdiag.NewRedactor().Redact(strings.Repeat("e", 190) + " " + secret)
		lines = append(lines, fmt.Sprintf("2026/10/08 12:00:00 [ERROR] 请求失败 client=cursor class=upstream_error error=%q", sinkError))
		leftovers = append(leftovers, cutLeftover(t, sinkError, secret))
	}
	writeDiagnosticLogLines(t, fixture.logsRoot, lines)
	master := fixture.credentialValue(t, "otel-master-token")
	requestID := fmt.Sprintf("diag-cut-%d", time.Now().UnixNano())
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientClaudeCode, Class: reqdiag.ClassUpstreamError,
		Status: 502, RequestID: requestID, Route: "/claude/v1/" + strings.Repeat("r", 230) + master})
	leftovers = append(leftovers, cutLeftover(t, recordedRoute(t, requestID), master))

	report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{ShowHosts: true}).Text
	for _, leftover := range leftovers {
		if strings.Contains(report, leftover) {
			t.Errorf("截断处残留的秘密前缀 %q 漏进了诊断信息", leftover)
		}
	}
}

// cutLeftover 返回 truncated 在省略号前残留的最长 secret 前缀;夹具没留下足够长的前缀时直接失败。
func cutLeftover(t *testing.T, truncated, secret string) string {
	t.Helper()
	body := strings.TrimSuffix(truncated, "…")
	for length := len(secret) - 1; length >= diagnosticCutLeftoverMin; length-- {
		if strings.HasSuffix(body, secret[:length]) {
			return secret[:length]
		}
	}
	t.Fatalf("夹具应让截断处留下秘密前缀: %q", truncated)
	return ""
}

func recordedRoute(t *testing.T, requestID string) string {
	t.Helper()
	for _, item := range reqdiag.Default().RecentUntruncated(reqdiag.ClientClaudeCode) {
		if item.RequestID == requestID {
			return item.Route
		}
	}
	t.Fatalf("最近失败里没有摘要 %s", requestID)
	return ""
}

func (fixture diagnosticFixture) credentialValue(t *testing.T, kind string) string {
	t.Helper()
	for _, credential := range fixture.credentials {
		if credential.kind == kind {
			return credential.value
		}
	}
	t.Fatalf("夹具里没有凭据 %s", kind)
	return ""
}
