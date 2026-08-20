package client

import (
	"errors"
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

// 三支的清理行为必须各不相同 —— 一刀切会各坏一边。
//
// 未信任支只「跳过」而不「清」，会让上次会话崩溃残留的 settings.json 继续指向
// 127.0.0.1:18080：MITM 在跑、Cursor 指着它、根证书不被信任 → Cursor 全部 TLS 失败，
// 且没有任何自愈路径。
func TestSyncCursorProxySettingsBranches(t *testing.T) {
	cases := []struct {
		name      string
		status    CursorCAStatus
		wantApply bool
		wantClear bool
	}{
		{"不支持的平台照旧写入", CursorCAStatus{Supported: false}, true, false},
		{"已信任写入", CursorCAStatus{Supported: true, Trusted: true}, true, false},
		{"探测失败既不写也不清", CursorCAStatus{Supported: true, ProbeFailed: true}, false, false},
		{"未信任必须清", CursorCAStatus{Supported: true}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recordingBackend{}
			swapTrustBackend(t, rec.backend())
			service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

			if err := service.syncCursorProxySettings(tc.status); err != nil {
				t.Fatalf("syncCursorProxySettings: %v", err)
			}
			if got := contains(rec.calls, "applysettings"); got != tc.wantApply {
				t.Fatalf("写入代理设置 = %v, want %v（调用 %v）", got, tc.wantApply, rec.calls)
			}
			if got := contains(rec.calls, "clearsettings"); got != tc.wantClear {
				t.Fatalf("清理代理设置 = %v, want %v（调用 %v）", got, tc.wantClear, rec.calls)
			}
		})
	}
}

// 只有「写入」失败才中断启动；未信任支的清理失败是尽力而为的自愈，不该把启动判失败。
func TestSyncCursorProxySettingsOnlyFailsOnApply(t *testing.T) {
	rec := &recordingBackend{
		applyErr: errors.New("写 settings.json 失败"),
		clearErr: errors.New("清 settings.json 失败"),
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if err := service.syncCursorProxySettings(CursorCAStatus{Supported: true, Trusted: true}); err == nil {
		t.Fatal("写入失败必须冒泡，否则启动会假装成功而 Cursor 未接管")
	}
	if err := service.syncCursorProxySettings(CursorCAStatus{Supported: true}); err != nil {
		t.Fatalf("未信任支的清理失败不应中断启动: %v", err)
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
