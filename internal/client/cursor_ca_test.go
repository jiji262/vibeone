package client

import (
	"os"
	"strings"
	"testing"
)

func TestDeriveCursorCAState(t *testing.T) {
	cases := []struct {
		name   string
		status CursorCAStatus
		want   CursorCAState
	}{
		{"不支持的平台优先于一切", CursorCAStatus{Supported: false, ProbeFailed: true}, CursorCAStateUnsupported},
		{"探测失败", CursorCAStatus{Supported: true, ProbeFailed: true}, CursorCAStateError},
		{"未安装", CursorCAStatus{Supported: true}, CursorCAStateUntrusted},
		{"未安装且有孤儿仍是未安装", CursorCAStatus{Supported: true, Orphans: []string{"AA"}}, CursorCAStateUntrusted},
		{"已安装无残留", CursorCAStatus{Supported: true, Trusted: true}, CursorCAStateOK},
		{"已安装但有孤儿", CursorCAStatus{Supported: true, Trusted: true, Orphans: []string{"AA"}}, CursorCAStateNeedsAttention},
		{"已安装但有 legacy", CursorCAStatus{Supported: true, Trusted: true, LegacyShared: []string{"BB"}}, CursorCAStateNeedsAttention},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveCursorCAState(tc.status); got != tc.want {
				t.Fatalf("DeriveCursorCAState() = %q, want %q", got, tc.want)
			}
		})
	}
}

// 门禁三支：不支持=放行（否则 Linux 从「写代理设置」退化成「不写」，是行为回归）；
// 探测失败=不放行（维持现状，既不写也不清）；未信任=不放行。
func TestShouldApplyProxySettings(t *testing.T) {
	cases := []struct {
		name   string
		status CursorCAStatus
		want   bool
	}{
		{"不支持的平台放行", CursorCAStatus{Supported: false}, true},
		{"已信任放行", CursorCAStatus{Supported: true, Trusted: true}, true},
		{"探测失败不放行", CursorCAStatus{Supported: true, ProbeFailed: true}, false},
		{"未信任不放行", CursorCAStatus{Supported: true}, false},
		{"探测失败优先于 Trusted 残值", CursorCAStatus{Supported: true, Trusted: true, ProbeFailed: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldApplyProxySettings(tc.status); got != tc.want {
				t.Fatalf("shouldApplyProxySettings() = %v, want %v", got, tc.want)
			}
		})
	}
}

// 拆分后 ApplyCursorProxySettings 不得再触碰信任库：
// 启动流程里任何 install/remove 都会让「用户点击后才装证书」的承诺失效。
func TestApplyCursorProxySettingsDoesNotTouchTrustStore(t *testing.T) {
	source, err := os.ReadFile("cursor.go")
	if err != nil {
		t.Fatalf("read cursor.go: %v", err)
	}
	body := applyProxySettingsBody(t, string(source))
	for _, forbidden := range []string{"InstallCACert", "RemoveCACertByFingerprint", "EnsureLegacySharedCACertRemoved"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("ApplyCursorProxySettings 不得调用 %s —— 证书操作只能由用户显式触发", forbidden)
		}
	}
}

// SetSystemNodeExtraCACerts 在 Windows 返回错误，拆分时不得把它提到 switch GOOS 之外。
func TestNodeExtraCACertsStaysPlatformGuarded(t *testing.T) {
	source, err := os.ReadFile("cursor.go")
	if err != nil {
		t.Fatalf("read cursor.go: %v", err)
	}
	body := applyProxySettingsBody(t, string(source))
	idx := strings.Index(body, "SetSystemNodeExtraCACerts")
	if idx < 0 {
		t.Fatal("ApplyCursorProxySettings 必须仍然设置 NODE_EXTRA_CA_CERTS（与退出时的 Clear 对称）")
	}
	if !strings.Contains(body[:idx], `"darwin"`) {
		t.Fatal("SetSystemNodeExtraCACerts 必须留在 darwin 分支内 —— 它在 Windows 返回错误，提出去会让启动失败")
	}
}

// CursorSettingsApplied 是死字段：经 proxy:state 抵达前端并写进 localStorage，
// 但全前端无任何组件消费它。删掉而不是再加一个。
func TestCursorSettingsAppliedFieldRemoved(t *testing.T) {
	source, err := os.ReadFile("lifecycle.go")
	if err != nil {
		t.Fatalf("read lifecycle.go: %v", err)
	}
	if strings.Contains(string(source), "CursorSettingsApplied") {
		t.Fatal("CursorSettingsApplied 应已删除")
	}
}

func applyProxySettingsBody(t *testing.T, source string) string {
	t.Helper()
	const marker = "func (s *ProxyService) ApplyCursorProxySettings() error {"
	start := strings.Index(source, marker)
	if start < 0 {
		t.Fatal("未找到 ApplyCursorProxySettings")
	}
	rest := source[start+len(marker):]
	end := strings.Index(rest, "\nfunc ")
	if end < 0 {
		return rest
	}
	return rest[:end]
}
