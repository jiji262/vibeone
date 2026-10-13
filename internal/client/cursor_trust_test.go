package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/certs"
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
	commonNames  [][]string
	calls        []string
	changes      []cursor.TrustChangeSet
	installed    []cursor.InstalledCACert
	legacy       []string
	listErr      error
	installErr   error
	proxyRunning bool
	applyErr     error
	clearErr     error
	injectErr    error
	restoreErr   error
}

func (r *recordingBackend) backend() trustBackend {
	return trustBackend{
		PlatformSupportsCAInstall: func() bool { return true },
		ListOurCACerts: func(_ context.Context, names ...string) ([]cursor.InstalledCACert, error) {
			r.commonNames = append(r.commonNames, append([]string(nil), names...))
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
		// 批量入口把变更集摊平成与逐个调用同形的调用序列，
		// 既保住原有的「先清残留再安装」顺序断言，又能验证两者在同一个变更集里。
		ApplyTrustChanges: func(_ context.Context, change cursor.TrustChangeSet) error {
			r.changes = append(r.changes, change)
			for _, fingerprint := range change.RemoveFingerprints {
				r.calls = append(r.calls, "remove:"+fingerprint)
			}
			if change.InstallCertPath != "" {
				r.calls = append(r.calls, "install")
				if r.installErr == nil {
					fingerprint, err := certs.FingerprintSHA1(change.InstallCertPEM)
					if err != nil {
						return err
					}
					r.installed = []cursor.InstalledCACert{{FingerprintSHA1: fingerprint}}
				}
			}
			return r.installErr
		},
		ClearCursorSettings: func(*ProxyService) error {
			r.calls = append(r.calls, "clearsettings")
			return r.clearErr
		},
		ApplyProxySettings: func(*ProxyService) error {
			r.calls = append(r.calls, "applysettings")
			return r.applyErr
		},
		InjectCursorAccount: func(*ProxyService) error {
			r.calls = append(r.calls, "injectaccount")
			return r.injectErr
		},
		RestoreCursorAccount: func(*ProxyService) error {
			r.calls = append(r.calls, "restoreaccount")
			return r.restoreErr
		},
		ProxyRunning: func(*ProxyService) bool { return r.proxyRunning },
	}
}

// testCertPEM 是 internal/certs/testdata 里那张 legacy 证书，指纹已知且稳定。
// 用真实证书而不是造假串，是为了让 certs.FingerprintSHA1/SHA256 走真实解析路径。
const testCertSHA1 = "91D513898BAB438BCF1CA9971F1082CFE54BF9A1"

func loadTestCertPEM(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "certs", "testdata", "legacy_shared_relay_ca.crt"))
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

// I6：移除同样要走批量入口，不能逐个调用——Windows 上每张残留各弹一次 UAC，
// N 张残留就是 N 次授权。编排层只准下发一个变更集，能不能合并交给平台层判断。
func TestRemoveCursorCATrustBatchesTargetsIntoOneChange(t *testing.T) {
	rec := &recordingBackend{
		installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}},
		legacy:    []string{"BBBB2222"},
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err != nil {
		t.Fatalf("RemoveCursorCATrust: %v", err)
	}

	if len(rec.changes) != 1 {
		t.Fatalf("必须只下发一个变更集（一次授权），实际 %d 次: %#v", len(rec.changes), rec.changes)
	}
	change := rec.changes[0]
	if change.InstallCertPath != "" {
		t.Fatalf("移除路径不应携带安装目标: %#v", change)
	}
	if len(change.RemoveFingerprints) != 2 {
		t.Fatalf("legacy 与当前证书指纹都必须进同一个变更集: %#v", change.RemoveFingerprints)
	}
	if !contains(rec.calls, "remove:BBBB2222") || !contains(rec.calls, "remove:"+testCertSHA1) {
		t.Fatalf("待删指纹必须都被传下去，实际 %v", rec.calls)
	}
}

// 同一张证书可能同时落进 status.LegacyShared 与 status.Orphans（见
// dedupeFingerprints 注释）。变更集不去重就会对同一指纹下发两次删除，第二次
// delete-certificate/-delstore 找不到条目而失败，把一次成功的清理冒泡成失败。
func TestRemoveCursorCATrustDedupesOverlappingLegacyAndOrphanFingerprints(t *testing.T) {
	rec := &recordingBackend{
		installed: []cursor.InstalledCACert{{FingerprintSHA1: "DUPFP1111"}},
		legacy:    []string{"DUPFP1111"},
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err != nil {
		t.Fatalf("RemoveCursorCATrust: %v", err)
	}

	if len(rec.changes) != 1 {
		t.Fatalf("必须只下发一个变更集，实际 %d 次: %#v", len(rec.changes), rec.changes)
	}
	if got := countFingerprint(rec.changes[0].RemoveFingerprints, "DUPFP1111"); got != 1 {
		t.Fatalf("同一指纹重复出现在 legacyShared 与 orphans 时，变更集里必须只保留一次，实际 %d 次: %#v",
			got, rec.changes[0].RemoveFingerprints)
	}
}

// 纯清理变更集失败必须冒泡，不能被批量入口悄悄吞掉——那样用户点「移除证书」
// 失败后界面却不报错，实际证书仍在信任库里。
func TestRemoveCursorCATrustPropagatesApplyError(t *testing.T) {
	rec := &recordingBackend{
		installed:  []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}},
		installErr: errors.New("清理失败"),
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err == nil {
		t.Fatal("批量入口报错时 RemoveCursorCATrust 必须冒泡，不能吞掉")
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

// spec §3.0：让 Windows 用一次授权把三件事一起做完。编排层只准下发一个变更集——
// 逐个调用在 Windows 上是 N+1 次 UAC，而用户在第 N 次点取消时信任库已被削掉一半、
// 新证书还没装上，返回的「用户取消」却把这场破坏说成什么都没发生。
func TestEnsureCursorCATrustBatchesResidueAndInstallIntoOneChange(t *testing.T) {
	rec := &recordingBackend{
		installed: []cursor.InstalledCACert{{FingerprintSHA1: "AAAA1111"}},
		legacy:    []string{"BBBB2222"},
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}

	if len(rec.changes) != 1 {
		t.Fatalf("必须只下发一个变更集（一次授权），实际 %d 次: %#v", len(rec.changes), rec.changes)
	}
	change := rec.changes[0]
	if len(change.RemoveFingerprints) != 2 {
		t.Fatalf("legacy 与孤儿必须进同一个变更集: %#v", change.RemoveFingerprints)
	}
	if change.InstallCertPath == "" {
		t.Fatal("安装必须与清理在同一个变更集里，否则仍是两次授权")
	}
	if firstIndexWithPrefix(rec.calls, "remove:") >= 0 && indexOf(rec.calls, "certfile") < 0 {
		t.Fatalf("落盘必须先于变更: %v", rec.calls)
	}
}

// 同上，安装路径的清理目标同样要去重：LegacyShared 与 Orphans 重叠的那张证书
// 只应该被清理一次，否则批量脚本会对着已经删掉的指纹再删一遍。
func TestEnsureCursorCATrustDedupesOverlappingLegacyAndOrphanFingerprints(t *testing.T) {
	rec := &recordingBackend{
		installed: []cursor.InstalledCACert{{FingerprintSHA1: "DUPFP1111"}},
		legacy:    []string{"DUPFP1111"},
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}

	if len(rec.changes) != 1 {
		t.Fatalf("必须只下发一个变更集，实际 %d 次: %#v", len(rec.changes), rec.changes)
	}
	if got := countFingerprint(rec.changes[0].RemoveFingerprints, "DUPFP1111"); got != 1 {
		t.Fatalf("同一指纹重复出现在 legacyShared 与 orphans 时，变更集里必须只保留一次，实际 %d 次: %#v",
			got, rec.changes[0].RemoveFingerprints)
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

// 移除同样要拒绝：用户点「移除证书」后授权框可能久久挂着，期间点退出会走完 teardown，
// 不查 quitting 就会在 teardown 之后继续清设置、删信任。
func TestRemoveCursorCATrustRefusesWhileQuitting(t *testing.T) {
	rec := &recordingBackend{installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}}}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}
	service.quitting.Store(true)

	if _, err := service.RemoveCursorCATrust(context.Background()); err == nil {
		t.Fatal("退出中应拒绝证书移除")
	}
	if contains(rec.calls, "clearsettings") {
		t.Fatalf("退出中不应再清 Cursor 代理设置: %v", rec.calls)
	}
	if firstIndexWithPrefix(rec.calls, "remove:") >= 0 {
		t.Fatalf("退出中不应删除信任库证书: %v", rec.calls)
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

func TestCollectCursorCAStatusUsesPersistedCNAfterRestart(t *testing.T) {
	certPEM := loadTestCertPEM(t)
	commonName, err := certs.SubjectCommonName(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	if commonName == certs.CASubjectCommonName {
		t.Fatal("fixture must retain a pre-rename CN")
	}
	rec := &recordingBackend{installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}}}
	swapTrustBackend(t, rec.backend())
	for i := 0; i < 2; i++ {
		service := &ProxyService{caCertPEM: certPEM}
		status := service.GetCursorCAStatus()
		if !status.Trusted || status.State != CursorCAStateOK {
			t.Fatalf("instance %d failed to detect persisted CA: %#v", i, status)
		}
		if names := rec.commonNames[i]; len(names) != 1 || names[0] != commonName {
			t.Fatalf("must query actual CA CN %q, got %v", commonName, names)
		}
	}
}

func TestEnsureCursorCATrustInvalidatesUntrustedCache(t *testing.T) {
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}
	if status := service.GetCursorCAStatus(); status.Trusted {
		t.Fatal("fixture must begin untrusted")
	}
	status, err := service.EnsureCursorCATrust(context.Background())
	if err != nil || !status.Trusted {
		t.Fatalf("install result = %#v, %v", status, err)
	}
	if refreshed := service.GetCursorCAStatus(); !refreshed.Trusted {
		t.Fatalf("old untrusted cache survived installation: %#v", refreshed)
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

func countFingerprint(items []string, want string) int {
	count := 0
	for _, item := range items {
		if item == want {
			count++
		}
	}
	return count
}

// dedupeFingerprints 直接单测：legacy 优先，顺序稳定，重复只保留第一次出现。
func TestDedupeFingerprintsKeepsOrderLegacyFirst(t *testing.T) {
	got := dedupeFingerprints([]string{"L1", "DUP"}, []string{"DUP", "O1"})
	want := []string{"L1", "DUP", "O1"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
