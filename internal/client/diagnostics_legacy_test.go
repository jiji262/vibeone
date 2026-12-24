package client

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/reqdiag"
)

func TestDiagnosticReportProtectsOldLogAfterUpgrade(t *testing.T) {
	for _, tc := range []struct{ name, data string }{
		{"missing", ""},
		{"unreadable", "{broken"},
		{"partial", `{"licenseKey":"VBON-1234-5678-ABCD-9876","longLicense":{"payload":"old-data","signature":"test-only"}}`},
		{"oversized", strings.Repeat(" ", maxLegacyReportBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newDiagnosticFixture(t)
			path := filepath.Join(appdata.DataRootPath(), "license.json")
			if tc.data != "" {
				writeLiveFile(t, path, tc.data)
			} else if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			const oldKey = "VBON-1234-5678-ABCD-9876"
			const normalized = "VBON12345678ABCD9876"
			writeDiagnosticLogLines(t, fixture.logsRoot, []string{
				"old " + oldKey + " / " + normalized, diagnosticPlainMarker,
			})
			report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
			if strings.Contains(report.Text, oldKey) || strings.Contains(report.Text, normalized) {
				t.Fatal("旧日志中的凭据未被遮蔽")
			}
			if tc.data == "" && !strings.Contains(report.Text, diagnosticPlainMarker) {
				t.Fatal("没有历史文件时应保留普通日志")
			}
			if tc.data != "" {
				assertFileContent(t, path, tc.data)
				if strings.Contains(report.Text, diagnosticPlainMarker) {
					t.Fatal("旧凭据损坏时不得附带无法可靠脱敏的旧日志")
				}
			}
		})
	}
}

// 旧版 sink 会先截断错误再写日志，此时文件可能已被用户清理。
func TestDiagnosticReportMasksCutKeysWithoutLegacyFile(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	if err := os.Remove(filepath.Join(appdata.DataRootPath(), "license.json")); err != nil {
		t.Fatal(err)
	}
	const prefix = "old "
	const sinkPadding = 182
	var leftovers []string
	lines := []string{diagnosticPlainMarker}
	for _, key := range []string{"VBON-1234-5678-ABCD-9876", "vbon12345678abcd9876"} {
		line := reqdiag.NewRedactor().Redact(strings.Repeat("x", sinkPadding) + prefix + key)
		leftovers = append(leftovers, cutLeftover(t, line, key))
		lines = append(lines, fmt.Sprintf("error=%q", line))
	}
	writeDiagnosticLogLines(t, fixture.logsRoot, lines)
	report := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{})
	if !strings.Contains(report.Text, diagnosticPlainMarker) {
		t.Fatal("缺少旧文件时应保留普通日志")
	}
	for _, leftover := range leftovers {
		if strings.Contains(report.Text, leftover) {
			t.Error("截断处残留的旧凭据前缀进入了诊断预览")
		}
	}
}
