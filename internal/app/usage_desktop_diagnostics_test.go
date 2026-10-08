package app

import (
	"context"
	"strings"
	"testing"

	"cursor/internal/client"
	usageRuntime "cursor/internal/usage/runtime"
)

func diagnosticUsageSection(t *testing.T, service *client.ProxyService) string {
	t.Helper()
	report, err := service.BuildDiagnosticReport(client.DiagnosticReportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(report.Text, "\n[usage]\n")
	if start < 0 {
		t.Fatalf("诊断信息缺少 usage 段落:\n%s", report.Text)
	}
	section := report.Text[start+len("\n[usage]\n"):]
	return section[:strings.Index(section, "\n[")]
}

// 桌面装配必须把用量 health 交给诊断信息:没接上时报「未就绪」(用量服务还没绑定),
// 而不是「未注入」;绑定之后改读真实的用量服务。
func TestDesktopUsageProxyOptionFeedsDiagnosticsUsageHealth(t *testing.T) {
	fixture := newDesktopCompositionFixture(t)
	desktop, err := newDesktopUsage(DesktopUsageConfig{OpenSequencer: func(string) (usageRuntime.RelaySequencer, error) {
		return &desktopSequencerStub{lease: fixture.lease}, nil
	}}, fixture.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	service := &client.ProxyService{}
	desktop.ProxyOption()(service)
	if section := diagnosticUsageSection(t, service); !strings.Contains(section, "usage service is not ready") {
		t.Fatalf("用量服务绑定前应如实报未就绪:\n%s", section)
	}
	if _, err := desktop.BindUsageService(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	section := diagnosticUsageSection(t, service)
	if strings.Contains(section, "not ready") || strings.Contains(section, "not attached") {
		t.Fatalf("绑定后应读真实的用量服务:\n%s", section)
	}
}
