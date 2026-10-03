package client

import (
	"context"
	"errors"
	"testing"
)

// 覆盖 Cursor 登录缓存与写 settings.json 必须同门：证书没装时我们不接管，
// 却把用户的 access/refresh token 换成本地假 token，官方服务端必然拒绝，
// 用户被迫重新登录一次——换不来任何接管能力的纯损失。
func TestSyncCursorProxySettingsInjectsAccountOnlyWhenSettingsApplied(t *testing.T) {
	cases := []struct {
		name        string
		status      CursorCAStatus
		wantInject  bool
		wantRestore bool
	}{
		{name: "已信任-写设置并注入", status: CursorCAStatus{Supported: true, Trusted: true}, wantInject: true},
		{name: "未信任-清设置并还原", status: CursorCAStatus{Supported: true}, wantRestore: true},
		{name: "探测失败-两边都不动", status: CursorCAStatus{Supported: true, ProbeFailed: true}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			rec := &recordingBackend{}
			swapTrustBackend(t, rec.backend())
			service := &ProxyService{}

			if err := service.syncCursorProxySettings(testCase.status); err != nil {
				t.Fatalf("syncCursorProxySettings: %v", err)
			}
			if got := contains(rec.calls, "injectaccount"); got != testCase.wantInject {
				t.Fatalf("注入登录缓存 = %t，期望 %t，实际调用 %v", got, testCase.wantInject, rec.calls)
			}
			if got := contains(rec.calls, "restoreaccount"); got != testCase.wantRestore {
				t.Fatalf("还原登录缓存 = %t，期望 %t，实际调用 %v", got, testCase.wantRestore, rec.calls)
			}
		})
	}
}

// 写设置失败就不能注入：settings.json 没写成，接管根本没生效，
// 这时覆盖登录缓存等于白白把用户踢下线。
func TestSyncCursorProxySettingsSkipsInjectWhenApplyFails(t *testing.T) {
	rec := &recordingBackend{applyErr: errors.New("写 settings.json 失败")}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{}

	if err := service.syncCursorProxySettings(CursorCAStatus{Supported: true, Trusted: true}); err == nil {
		t.Fatal("写设置失败必须冒泡")
	}
	if contains(rec.calls, "injectaccount") {
		t.Fatalf("写设置失败时不应覆盖登录缓存，实际 %v", rec.calls)
	}
}

// 注入失败不阻断启动：接管本身已经生效，登录缓存只是锦上添花。
func TestSyncCursorProxySettingsToleratesInjectFailure(t *testing.T) {
	rec := &recordingBackend{injectErr: errors.New("备份 Cursor 登录缓存失败")}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{}

	if err := service.syncCursorProxySettings(CursorCAStatus{Supported: true, Trusted: true}); err != nil {
		t.Fatalf("注入失败不应让启动失败: %v", err)
	}
}

// 「移除证书」的界面承诺是回到直连官方。只清 settings.json 不还原登录缓存，
// Cursor 就带着一个官方服务端必拒的 token 去直连，用户被迫重新登录。
func TestRemoveCursorCATrustRestoresAccountBeforeDeletingTrust(t *testing.T) {
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err != nil {
		t.Fatalf("RemoveCursorCATrust: %v", err)
	}
	restoreAt := indexOf(rec.calls, "restoreaccount")
	if restoreAt < 0 {
		t.Fatalf("移除证书必须还原 Cursor 登录缓存，实际 %v", rec.calls)
	}
	removeAt := firstIndexWithPrefix(rec.calls, "remove:")
	if removeAt >= 0 && restoreAt > removeAt {
		t.Fatalf("还原登录缓存必须在删信任之前，实际 %v", rec.calls)
	}
}

// 安装证书成功后补写设置的那条路径同样要注入——它与启动门禁是同一道门。
func TestEnsureCursorCATrustInjectsAccountAfterApplyingSettings(t *testing.T) {
	rec := &recordingBackend{proxyRunning: true}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}
	applyAt := indexOf(rec.calls, "applysettings")
	injectAt := indexOf(rec.calls, "injectaccount")
	if injectAt < 0 {
		t.Fatalf("安装成功并补写设置后必须注入登录缓存，实际 %v", rec.calls)
	}
	if injectAt < applyAt {
		t.Fatalf("注入必须在写设置之后，实际 %v", rec.calls)
	}
}

// 停止服务同样清 settings.json，Cursor 随即回到直连官方：登录缓存必须一起还原。
func TestStopProxyRestoresCursorAccountState(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())

	configPath, dir, store := newTestClientStore(t)
	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}

	if _, err := service.StopProxy(); err != nil {
		t.Fatalf("StopProxy: %v", err)
	}
	if !contains(rec.calls, "restoreaccount") {
		t.Fatalf("停止服务必须还原 Cursor 登录缓存，实际 %v", rec.calls)
	}
}

// 服务未运行时不写设置，也就不该覆盖登录缓存。
func TestEnsureCursorCATrustSkipsAccountInjectWhenNotRunning(t *testing.T) {
	rec := &recordingBackend{proxyRunning: false}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}
	if contains(rec.calls, "injectaccount") {
		t.Fatalf("未写设置就不应覆盖登录缓存，实际 %v", rec.calls)
	}
}
