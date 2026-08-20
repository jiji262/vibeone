package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/cursor"
)

// swapTrustBackend 在测试期间替换平台调用，并在测试结束时自动恢复。
func swapTrustBackend(t *testing.T, fake trustBackend) {
	t.Helper()
	original := trustOps
	trustOps = fake
	t.Cleanup(func() { trustOps = original })
}

// recordingBackend 记录调用顺序。顺序是这两个函数唯一的正确性来源。
type recordingBackend struct {
	calls        []string
	installed    []cursor.InstalledCACert
	legacy       []string
	listErr      error
	installErr   error
	proxyRunning bool
	applyErr     error
}

func (r *recordingBackend) backend() trustBackend {
	return trustBackend{
		PlatformSupportsCAInstall: func() bool { return true },
		ListOurCACerts: func(context.Context) ([]cursor.InstalledCACert, error) {
			r.calls = append(r.calls, "list")
			return r.installed, r.listErr
		},
		InstalledLegacySharedCAs: func(context.Context) []string {
			r.calls = append(r.calls, "legacy")
			return r.legacy
		},
		EnsureCACertFile: func([]byte, string) (string, error) {
			r.calls = append(r.calls, "certfile")
			return "/tmp/ca.crt", nil
		},
		RemoveCACertByFingerprint: func(_ context.Context, fp string) error {
			r.calls = append(r.calls, "remove:"+fp)
			return nil
		},
		InstallCACert: func(context.Context, []byte, string) error {
			r.calls = append(r.calls, "install")
			return r.installErr
		},
		ClearCursorSettings: func(*ProxyService) error {
			r.calls = append(r.calls, "clearsettings")
			return nil
		},
		ApplyProxySettings: func(*ProxyService) error {
			r.calls = append(r.calls, "applysettings")
			return r.applyErr
		},
		ProxyRunning: func(*ProxyService) bool { return r.proxyRunning },
	}
}

// testCertPEM 是 internal/certs/testdata 里那张 legacy 证书，指纹已知且稳定。
// 用真实证书而不是造假串，是为了让 certs.FingerprintSHA1/SHA256 走真实解析路径。
const testCertSHA1 = "91D513898BAB438BCF1CA9971F1082CFE54BF9A1"

func loadTestCertPEM(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "certs", "testdata", "legacy_cursorhub_ca.crt"))
	if err != nil {
		t.Fatalf("read test cert: %v", err)
	}
	return data
}

// 移除的顺序是硬要求：先清代理设置，再删信任。
// 反过来会留一个窗口——Cursor 仍指向本地代理、MITM 仍在跑并用一张不再被信任的根签叶证书，
// 用户看到的是 TLS 报错而不是「退回官方」。
func TestRemoveCursorCATrustClearsSettingsBeforeDeletingTrust(t *testing.T) {
	rec := &recordingBackend{installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}}}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err != nil {
		t.Fatalf("RemoveCursorCATrust: %v", err)
	}

	clearAt := indexOf(rec.calls, "clearsettings")
	removeAt := firstIndexWithPrefix(rec.calls, "remove:")
	if clearAt < 0 {
		t.Fatalf("未清理 Cursor 代理设置: %v", rec.calls)
	}
	if removeAt < 0 {
		t.Fatalf("未删除信任库证书: %v", rec.calls)
	}
	if clearAt > removeAt {
		t.Fatalf("顺序错误：必须先清代理设置再删信任，实际 %v", rec.calls)
	}
}

// 移除不得删除应用自己的 ca.crt / ca.key —— 删了下次启动会重新生成，反而产生新孤儿。
func TestRemoveCursorCATrustOnlyTouchesTrustStore(t *testing.T) {
	rec := &recordingBackend{installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}}}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err != nil {
		t.Fatalf("RemoveCursorCATrust: %v", err)
	}
	for _, call := range rec.calls {
		if call == "certfile" {
			t.Fatal("移除路径不应触碰 ca.crt 落盘")
		}
	}
}

// 安装是复合操作：先清 legacy 与孤儿，再装当前证书。
// 反过来会让刚装好的证书被随后的清理误删。
func TestEnsureCursorCATrustRemovesResidueBeforeInstalling(t *testing.T) {
	rec := &recordingBackend{
		installed: []cursor.InstalledCACert{{FingerprintSHA1: "AAAA1111"}},
		legacy:    []string{"BBBB2222"},
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}

	installAt := indexOf(rec.calls, "install")
	if installAt < 0 {
		t.Fatalf("未执行安装: %v", rec.calls)
	}
	for i, call := range rec.calls {
		if strings.HasPrefix(call, "remove:") && i > installAt {
			t.Fatalf("残留清理必须在安装之前，实际 %v", rec.calls)
		}
	}
	if !contains(rec.calls, "remove:AAAA1111") || !contains(rec.calls, "remove:BBBB2222") {
		t.Fatalf("孤儿与 legacy 都必须被清理，实际 %v", rec.calls)
	}
}

// 首次使用的主路径：启动时门禁判未信任而跳过写代理设置，用户随后点「安装证书」成功。
// 若安装后不补写，Cursor 的 settings.json 里没有 http.proxy、NODE_EXTRA_CA_CERTS 也没设，
// 界面却已显示「转发中」—— 宣称接管而实际一个字节都没走 CursorHub。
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

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("写代理设置失败不应让整个安装失败: %v", err)
	}
	if firstIndexWithPrefix(rec.calls, "remove:") >= 0 && indexOf(rec.calls, "applysettings") <
		firstIndexWithPrefix(rec.calls, "remove:") {
		t.Fatalf("不得在写设置失败后回滚信任，实际 %v", rec.calls)
	}
}

// 退出中必须拒绝新的证书操作：外部命令会阻塞在系统授权框上，用户不作为可无限久。
func TestEnsureCursorCATrustRefusesWhileQuitting(t *testing.T) {
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}
	service.quitting.Store(true)

	if _, err := service.EnsureCursorCATrust(context.Background()); err == nil {
		t.Fatal("退出中应拒绝证书安装")
	}
	if contains(rec.calls, "install") {
		t.Fatalf("退出中不应执行安装: %v", rec.calls)
	}
}

// 探测失败必须设 ProbeFailed，不能静默返回零值。
// 零值意味着 Trusted=false 且 ProbeFailed=false，门禁会把「探测失败」误判成
// 「明确未安装」，于是静默关闭 Cursor 接管而不给任何提示。
func TestCollectCursorCAStatusSetsProbeFailedOnListError(t *testing.T) {
	rec := &recordingBackend{listErr: errors.New("keychain is locked")}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	status := service.collectCursorCAStatus(context.Background())
	if !status.ProbeFailed {
		t.Fatalf("枚举失败必须设 ProbeFailed，实际 %#v", status)
	}
	if status.LastError == "" {
		t.Fatal("ProbeFailed 时必须带上原因，否则用户无从排查")
	}
	if shouldApplyProxySettings(status) {
		t.Fatal("探测失败时门禁必须不放行")
	}
}

// 证书 PEM 损坏同样是探测失败，不是「未安装」。
func TestCollectCursorCAStatusSetsProbeFailedOnBadPEM(t *testing.T) {
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: []byte("not a pem")}

	status := service.collectCursorCAStatus(context.Background())
	if !status.ProbeFailed {
		t.Fatalf("PEM 解析失败必须设 ProbeFailed，实际 %#v", status)
	}
}

// 当前证书归 Trusted，其余同 CN 的归 Orphans —— 这是 5 态派生的输入，分错会全盘错。
func TestCollectCursorCAStatusSeparatesTrustedFromOrphans(t *testing.T) {
	rec := &recordingBackend{installed: []cursor.InstalledCACert{
		{FingerprintSHA1: testCertSHA1},
		{FingerprintSHA1: "DEADBEEF00000000000000000000000000000000"},
	}}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	status := service.collectCursorCAStatus(context.Background())
	if !status.Trusted {
		t.Fatalf("当前证书在库中却未判为 Trusted: %#v", status)
	}
	if len(status.Orphans) != 1 || status.Orphans[0] != "DEADBEEF00000000000000000000000000000000" {
		t.Fatalf("孤儿识别错误: %#v", status.Orphans)
	}
	if got := DeriveCursorCAState(status); got != CursorCAStateNeedsAttention {
		t.Fatalf("有孤儿时应派生成 needs_attention，实际 %q", got)
	}
}

// State 必须在 collectCursorCAStatus 的每一条返回路径都被回填——漏一条,
// 前端拿到的 state 就是空字符串,会被兜底显示成 unsupported,
// 而实际原因可能是探测失败、有残留证书等完全不同的情况。
func TestCollectCursorCAStatusAlwaysSetsState(t *testing.T) {
	t.Run("不支持的平台", func(t *testing.T) {
		rec := &recordingBackend{}
		backend := rec.backend()
		backend.PlatformSupportsCAInstall = func() bool { return false }
		swapTrustBackend(t, backend)
		service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

		status := service.collectCursorCAStatus(context.Background())
		if status.State != CursorCAStateUnsupported {
			t.Fatalf("State = %q, want %q", status.State, CursorCAStateUnsupported)
		}
	})

	t.Run("证书 PEM 损坏", func(t *testing.T) {
		rec := &recordingBackend{}
		swapTrustBackend(t, rec.backend())
		service := &ProxyService{caCertPEM: []byte("not a pem")}

		status := service.collectCursorCAStatus(context.Background())
		if status.State != CursorCAStateError {
			t.Fatalf("State = %q, want %q", status.State, CursorCAStateError)
		}
	})

	t.Run("枚举信任库失败", func(t *testing.T) {
		rec := &recordingBackend{listErr: errors.New("keychain is locked")}
		swapTrustBackend(t, rec.backend())
		service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

		status := service.collectCursorCAStatus(context.Background())
		if status.State != CursorCAStateError {
			t.Fatalf("State = %q, want %q", status.State, CursorCAStateError)
		}
	})

	t.Run("已安装无残留", func(t *testing.T) {
		rec := &recordingBackend{installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}}}
		swapTrustBackend(t, rec.backend())
		service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

		status := service.collectCursorCAStatus(context.Background())
		if status.State != CursorCAStateOK {
			t.Fatalf("State = %q, want %q", status.State, CursorCAStateOK)
		}
	})

	t.Run("已安装但有孤儿", func(t *testing.T) {
		rec := &recordingBackend{installed: []cursor.InstalledCACert{
			{FingerprintSHA1: testCertSHA1},
			{FingerprintSHA1: "DEADBEEF00000000000000000000000000000000"},
		}}
		swapTrustBackend(t, rec.backend())
		service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

		status := service.collectCursorCAStatus(context.Background())
		if status.State != CursorCAStateNeedsAttention {
			t.Fatalf("State = %q, want %q", status.State, CursorCAStateNeedsAttention)
		}
	})
}

// 不支持的平台不应执行任何探测——那些平台上探测本来就不可能成功。
func TestCollectCursorCAStatusSkipsProbeOnUnsupportedPlatform(t *testing.T) {
	rec := &recordingBackend{}
	backend := rec.backend()
	backend.PlatformSupportsCAInstall = func() bool { return false }
	swapTrustBackend(t, backend)
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	status := service.collectCursorCAStatus(context.Background())
	if status.Supported || status.ProbeFailed {
		t.Fatalf("不支持的平台应是 Supported=false 且非探测失败: %#v", status)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("不支持的平台不应发起任何探测调用: %v", rec.calls)
	}
	if !shouldApplyProxySettings(status) {
		t.Fatal("不支持的平台门禁必须放行，否则是行为回归")
	}
}

func indexOf(items []string, want string) int {
	for i, item := range items {
		if item == want {
			return i
		}
	}
	return -1
}

func firstIndexWithPrefix(items []string, prefix string) int {
	for i, item := range items {
		if strings.HasPrefix(item, prefix) {
			return i
		}
	}
	return -1
}

func contains(items []string, want string) bool { return indexOf(items, want) >= 0 }
