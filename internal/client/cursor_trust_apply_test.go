package client

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"cursor/internal/cursor"
)

func TestEnsureCursorCATrustRequiresVerifiedInstallation(t *testing.T) {
	for _, probeErr := range []error{nil, errors.New("keychain is locked")} {
		t.Run(fmt.Sprint(probeErr), func(t *testing.T) {
			rec := &recordingBackend{proxyRunning: true}
			backend := rec.backend()
			// The installer exits successfully without making the current CA detectable.
			backend.ApplyTrustChanges = func(context.Context, cursor.TrustChangeSet) error {
				rec.listErr = probeErr
				return nil
			}
			swapTrustBackend(t, backend)
			service := &ProxyService{caCertPEM: loadTestCertPEM(t)}
			status, err := service.EnsureCursorCATrust(context.Background())
			if err == nil || status.Trusted {
				t.Fatalf("unverified install must fail: %#v, %v", status, err)
			}
			if contains(rec.calls, "applysettings") || contains(rec.calls, "injectaccount") {
				t.Fatalf("unverified install must not take over Cursor: %v", rec.calls)
			}
		})
	}
}

func TestEnsureCursorCATrustAllowsVerifiedCAWithResidue(t *testing.T) {
	rec := &recordingBackend{proxyRunning: true}
	backend := rec.backend()
	backend.ApplyTrustChanges = func(context.Context, cursor.TrustChangeSet) error {
		rec.installed = []cursor.InstalledCACert{
			{FingerprintSHA1: testCertSHA1},
			{FingerprintSHA1: "OLD"},
		}
		return nil
	}
	swapTrustBackend(t, backend)
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}
	status, err := service.EnsureCursorCATrust(context.Background())
	if err != nil || !status.Trusted || status.State != CursorCAStateNeedsAttention {
		t.Fatalf("verified CA with residue remains usable: %#v, %v", status, err)
	}
	if !contains(rec.calls, "applysettings") {
		t.Fatal("verified CA must still apply proxy settings")
	}
}

// 首次使用的主路径：启动时门禁判未信任而跳过写代理设置，用户随后点「安装证书」成功。
// 若安装后不补写，Cursor 的 settings.json 里没有 http.proxy、NODE_EXTRA_CA_CERTS 也没设，
// 界面却已显示「转发中」—— 宣称接管而实际一个字节都没走 VibeOne。
func TestEnsureCursorCATrustAppliesProxySettingsAfterInstall(t *testing.T) {
	rec := &recordingBackend{proxyRunning: true}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}

	installAt := indexOf(rec.calls, "install")
	applyAt := indexOf(rec.calls, "applysettings")
	if applyAt < 0 {
		t.Fatalf("安装成功后必须补写 Cursor 代理设置，实际 %v", rec.calls)
	}
	if applyAt < installAt {
		t.Fatalf("写代理设置必须在安装之后，实际 %v", rec.calls)
	}
}

// 服务没在跑时不能写：settings.json 会指向一个没在监听的端口。
func TestEnsureCursorCATrustSkipsProxySettingsWhenNotRunning(t *testing.T) {
	rec := &recordingBackend{proxyRunning: false}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}
	if contains(rec.calls, "applysettings") {
		t.Fatalf("服务未运行时不应写 Cursor 代理设置，实际 %v", rec.calls)
	}
}

// 安装失败就不该写代理设置：证书没进信任库，写了只会让 Cursor 全部 TLS 失败。
func TestEnsureCursorCATrustSkipsProxySettingsWhenInstallFails(t *testing.T) {
	rec := &recordingBackend{proxyRunning: true, installErr: errors.New("用户取消了授权")}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err == nil {
		t.Fatal("安装失败必须返回错误")
	}
	if contains(rec.calls, "applysettings") {
		t.Fatalf("安装失败时不应写 Cursor 代理设置，实际 %v", rec.calls)
	}
}

// 写代理设置失败不回滚信任：证书装好了是事实，回滚会把用户刚授权的结果白白丢掉。
func TestEnsureCursorCATrustKeepsTrustWhenProxySettingsFail(t *testing.T) {
	rec := &recordingBackend{proxyRunning: true, applyErr: errors.New("写 settings.json 失败")}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	status, err := service.EnsureCursorCATrust(context.Background())
	if err != nil {
		t.Fatalf("写代理设置失败不应让整个安装失败: %v", err)
	}
	if !status.Trusted || status.ProbeFailed || status.LastError != rec.applyErr.Error() {
		t.Fatalf("应同时返回证书已受信任和本次设置写入失败的原因: %#v", status)
	}
	if contains(rec.calls, "injectaccount") {
		t.Fatal("配置冲突时不得更改登录缓存")
	}
	if firstIndexWithPrefix(rec.calls, "remove:") >= 0 && indexOf(rec.calls, "applysettings") <
		firstIndexWithPrefix(rec.calls, "remove:") {
		t.Fatalf("不得在写设置失败后回滚信任，实际 %v", rec.calls)
	}
}
