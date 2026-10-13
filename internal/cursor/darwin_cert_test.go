//go:build darwin

package cursor

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// security find-certificate -a -Z -c "<CN>" 的真实输出形状（本机实测截取）。
const fakeFindCertificateOutput = `SHA-1 hash: 556F94D1F23087CF7AA3EBD58348E53495DA3D04
SHA-256 hash: BD657EACBB7CA68359ACE1D3591419C26BC38000000000000000000000000000
keychain: "/Users/tester/Library/Keychains/login.keychain-db"
    "labl"<blob>="VibeOne Local Relay CA"
SHA-1 hash: AA11BB22CC33DD44EE55FF66778899AABBCCDDEE
SHA-256 hash: 1111111111111111111111111111111111111111111111111111111111111111
keychain: "/Users/tester/Library/Keychains/login.keychain-db"
    "labl"<blob>="VibeOne Local Relay CA"
`

func TestListOurCACertsParsesAllFingerprints(t *testing.T) {
	swapCommandRunner(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != darwinSecurityExe {
			t.Fatalf("unexpected command %q", name)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "find-certificate") || !strings.Contains(joined, "-c") {
			t.Fatalf("expected CN enumeration, got args %q", joined)
		}
		return []byte(fakeFindCertificateOutput), nil
	})

	found, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("got %d certs, want 2: %#v", len(found), found)
	}
	if found[0].FingerprintSHA1 != "556F94D1F23087CF7AA3EBD58348E53495DA3D04" {
		t.Fatalf("first fingerprint = %q", found[0].FingerprintSHA1)
	}
	if found[1].FingerprintSHA1 != "AA11BB22CC33DD44EE55FF66778899AABBCCDDEE" {
		t.Fatalf("second fingerprint = %q", found[1].FingerprintSHA1)
	}
}

func TestListOurCACertsIncludesPersistedCN(t *testing.T) {
	const persistedCN = "Previous Installation CA"
	var names []string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if len(args) != 6 || args[0] != "find-certificate" || args[1] != "-a" || args[2] != "-Z" || args[3] != "-c" || args[5] != darwinLoginKeychainName {
			t.Fatalf("unexpected enumeration arguments: %v", args)
		}
		names = append(names, args[4])
		if args[4] == persistedCN {
			return []byte(fakeFindCertificateOutput), nil
		}
		return nil, &fakeExitError{code: darwinSecurityItemNotFound}
	})
	got, err := ListOurCACerts(context.Background(), persistedCN, persistedCN, "")
	if err != nil || len(got) != 2 {
		t.Fatalf("persisted CN must be detectable even when new CN is absent: %#v, %v", got, err)
	}
	if len(names) != 2 || names[1] != persistedCN {
		t.Fatalf("expected new and persisted CN once each, got %v", names)
	}
}

func TestListOurCACertsDedupesOverlappingCNResults(t *testing.T) {
	calls := 0
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		calls++
		return []byte(fakeFindCertificateOutput), nil
	})
	got, err := ListOurCACerts(context.Background(), "Previous Installation CA")
	if err != nil || calls != 2 || len(got) != 2 {
		t.Fatalf("overlapping CN matches must not duplicate fingerprints: %#v, %v (calls=%d)", got, err, calls)
	}
}

func TestListOurCACertsPropagatesPersistedCNQueryFailure(t *testing.T) {
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[4] == "Previous Installation CA" {
			return nil, &fakeExitError{code: 1}
		}
		return []byte(fakeFindCertificateOutput), nil
	})
	if _, err := ListOurCACerts(context.Background(), "Previous Installation CA"); err == nil {
		t.Fatal("failure reading persisted CN must propagate even if new CN query succeeds")
	}
}

// 一张都没有时 security 退出码非零，这不是错误，是「空集」。
func TestListOurCACertsTreatsNotFoundAsEmpty(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n"),
			&fakeExitError{code: 44}
	})
	found, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("空集不应返回错误: %v", err)
	}
	if len(found) != 0 {
		t.Fatalf("want empty, got %#v", found)
	}
}

// 命令根本没跑起来（二进制不存在）必须冒泡。
func TestListOurCACertsPropagatesSpawnFailure(t *testing.T) {
	boom := errors.New("exec: \"security\": executable file not found in $PATH")
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, boom
	})
	if _, err := ListOurCACerts(context.Background()); err == nil {
		t.Fatal("expected error to propagate")
	}
}

// 命令跑了但以非 44 的码退出（权限不足、钥匙串被锁）同样必须冒泡。
// 这是最容易被写错的一支：*exec.ExitError 也实现 ExitCode()，
// 若不校验具体码就会把真实故障静默吞成「一张证书都没装」，
// 上层随即判 Trusted=false 并关闭 Cursor 接管，且无从排查。
func TestListOurCACertsPropagatesNonNotFoundExit(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("SecKeychainCopySearchList: User interaction is not allowed."), &fakeExitError{code: 1}
	})
	if _, err := ListOurCACerts(context.Background()); err == nil {
		t.Fatal("非 errSecItemNotFound 的退出码必须冒泡，不能当成空集")
	}
}

// InstallCACert 不得因「证书已在库」而短路 —— 证书在钥匙串但信任被改成「永不信任」时，
// 旧的 EnsureCACertInstalled 会永久跳过重装，用户侧表现为 Cursor 永远 TLS 失败而应用显示已安装。
func TestInstallCACertAlwaysRunsAddTrustedCert(t *testing.T) {
	var sawAddTrusted bool
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "add-trusted-cert") {
			sawAddTrusted = true
		}
		return []byte(fakeFindCertificateOutput), nil
	})
	if err := InstallCACert(context.Background(), []byte("unused"), "/tmp/ca.crt"); err != nil {
		t.Fatalf("InstallCACert: %v", err)
	}
	if !sawAddTrusted {
		t.Fatal("add-trusted-cert 未被执行 —— 不允许因已安装而短路")
	}
}

// security find-certificate -a -Z -p 的真实输出形状：加了 -p 之后没有 keychain: 行，
// PEM 块紧跟在该证书的 SHA-1 hash: 行之后。两张证书用于验证按指纹选块。
const fakeFindCertificatePEMOutput = `SHA-256 hash: BD657EACBB7CA68359ACE1D3591419C26BC38000000000000000000000000000
SHA-1 hash: AA11BB22
-----BEGIN CERTIFICATE-----
QUExMUJCMjJmaXJzdGNlcnRib2R5
-----END CERTIFICATE-----
SHA-256 hash: 1111111111111111111111111111111111111111111111111111111111111111
SHA-1 hash: DDDD4444
-----BEGIN CERTIFICATE-----
RERERDQ0NDRzZWNvbmRjZXJ0Ym9keQ==
-----END CERTIFICATE-----
`

// removeStepRunner 造一个三步移除流程的 fake：导出恒定返回上面的 PEM 输出，
// remove-trusted-cert 的返回由调用方决定，其余命令成功。
func removeStepRunner(steps *[]string, trustOut []byte, trustErr error) commandRunner {
	return func(_ context.Context, _ string, args ...string) ([]byte, error) {
		*steps = append(*steps, args[0])
		switch args[0] {
		case "find-certificate":
			return []byte(fakeFindCertificatePEMOutput), nil
		case "remove-trusted-cert":
			return trustOut, trustErr
		}
		return nil, nil
	}
}

func TestRemoveCACertByFingerprintIssuesBothSteps(t *testing.T) {
	var steps []string
	swapCommandRunner(t, removeStepRunner(&steps, nil, nil))
	if err := RemoveCACertByFingerprint(context.Background(), "AA11BB22"); err != nil {
		t.Fatalf("RemoveCACertByFingerprint: %v", err)
	}
	// 导出是第一步的前置：remove-trusted-cert 要文件路径，得先按指纹把证书捞出来。
	want := []string{"find-certificate", "remove-trusted-cert", "delete-certificate"}
	if len(steps) != len(want) || steps[0] != want[0] || steps[1] != want[1] || steps[2] != want[2] {
		t.Fatalf("steps = %v, want %v（只做 delete-certificate 会留 admin 域孤儿信任条目）", steps, want)
	}
}

// remove-trusted-cert 的入参只有 [-d] certFile —— 它不接受 -Z（那是 delete-certificate
// 的旗标）。传 -Z 会让第一步 100% 失败：admin 域的信任条目永远删不掉，而 find-certificate
// 又看不到 admin 域，于是状态报「未安装」而系统里躺着残留。
func TestRemoveCACertNeverPassesZToRemoveTrustedCert(t *testing.T) {
	var trustArgs []string
	var certBody []byte
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] != "remove-trusted-cert" {
			if args[0] == "find-certificate" {
				return []byte(fakeFindCertificatePEMOutput), nil
			}
			return nil, nil
		}
		trustArgs = append([]string{}, args...)
		// 最后一个参数必须是**当时确实存在**的证书文件（临时目录 defer 删，
		// 所以只能在命令执行的这一刻验证）。
		body, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			t.Errorf("最后一个参数必须是当时存在的证书文件: %v", err)
		}
		certBody = body
		return nil, nil
	})

	if err := RemoveCACertByFingerprint(context.Background(), "DDDD4444"); err != nil {
		t.Fatalf("RemoveCACertByFingerprint: %v", err)
	}
	if trustArgs == nil {
		t.Fatal("remove-trusted-cert 未被执行")
	}
	for _, arg := range trustArgs {
		if arg == "-Z" {
			t.Fatalf("remove-trusted-cert 不接受 -Z，实际参数 %v", trustArgs)
		}
	}
	// 导出必须按指纹选块，不能按 CN：legacy whistle CA 的 CN 与我们的不同。
	if !strings.Contains(string(certBody), "RERERDQ0NDRzZWNvbmRjZXJ0Ym9keQ==") {
		t.Fatalf("导出的应是 DDDD4444 那张证书，实际 %q", certBody)
	}
}

// I6：纯清理变更集（RemoveCursorCATrust 的移除路径，没有安装目标）没有
// 「装好了」可以兜底，清理失败必须冒泡——不然用户点「移除证书」失败后
// 界面却不报错，证书其实还在登录钥匙串里。
func TestApplyTrustChangesRemoveOnlyPropagatesCleanupFailure(t *testing.T) {
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "find-certificate":
			return []byte(fakeFindCertificatePEMOutput), nil
		case "remove-trusted-cert":
			return []byte("Usage: remove-trusted-cert [-d] certFile\n"), &fakeExitError{code: 2}
		}
		return nil, nil
	})
	err := ApplyTrustChanges(context.Background(), TrustChangeSet{RemoveFingerprints: []string{"AA11BB22"}})
	if err == nil {
		t.Fatal("纯清理变更集里清理失败必须冒泡")
	}
}

// 安装成功、清理失败：不能算整体失败——与 Windows 侧 windowsCleanupFailedCode
// 同一语义，留给 needs_attention 状态兜底，不能连带跳过安装后的代理设置写入。
func TestApplyTrustChangesInstallSwallowsCleanupFailure(t *testing.T) {
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "find-certificate":
			return []byte(fakeFindCertificatePEMOutput), nil
		case "remove-trusted-cert":
			return []byte("Usage: remove-trusted-cert [-d] certFile\n"), &fakeExitError{code: 2}
		}
		return nil, nil
	})
	err := ApplyTrustChanges(context.Background(), TrustChangeSet{
		RemoveFingerprints: []string{"AA11BB22"},
		InstallCertPEM:     []byte("unused"),
		InstallCertPath:    "/tmp/ca.crt",
	})
	if err != nil {
		t.Fatalf("安装成功时清理失败不应算整体失败: %v", err)
	}
}

// 参数非法（合并输出含 "Usage:"）说明我们调用方式错了，必须冒泡。
// 无差别降级成 Infof 正是 -Z 这个 bug 能潜伏至今的根因。
func TestRemoveCACertBubblesUsageError(t *testing.T) {
	var steps []string
	swapCommandRunner(t, removeStepRunner(&steps,
		[]byte("Usage: remove-trusted-cert [-d] certFile\n"), &fakeExitError{code: 2}))
	if err := RemoveCACertByFingerprint(context.Background(), "AA11BB22"); err == nil {
		t.Fatal("remove-trusted-cert 报 Usage 时必须返回 error，不能吞掉后返回 nil")
	}
}

// 不含 "Usage:" 的失败是「本来就没有信任设置」，属正常情况：
// 继续走 delete-certificate，整体返回 nil。
func TestRemoveCACertTreatsMissingTrustSettingsAsBenign(t *testing.T) {
	var steps []string
	swapCommandRunner(t, removeStepRunner(&steps,
		[]byte("SecTrustSettingsRemoveTrustSettings: The specified item could not be found in the keychain.\n"),
		&fakeExitError{code: 1}))
	if err := RemoveCACertByFingerprint(context.Background(), "AA11BB22"); err != nil {
		t.Fatalf("本就没有信任设置不是故障，不应返回错误: %v", err)
	}
	if len(steps) == 0 || steps[len(steps)-1] != "delete-certificate" {
		t.Fatalf("第一步失败后仍必须执行 delete-certificate，实际 %v", steps)
	}
}

// 证书压根不在钥匙串时没有信任设置可删：跳过第一步，直接删证书本体。
func TestRemoveCACertSkipsTrustStepWhenCertAbsent(t *testing.T) {
	var steps []string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		steps = append(steps, args[0])
		return nil, nil
	})
	if err := RemoveCACertByFingerprint(context.Background(), "NOTTHERE"); err != nil {
		t.Fatalf("RemoveCACertByFingerprint: %v", err)
	}
	for _, step := range steps {
		if step == "remove-trusted-cert" {
			t.Fatalf("证书不在钥匙串时不应执行 remove-trusted-cert，实际 %v", steps)
		}
	}
	if len(steps) == 0 || steps[len(steps)-1] != "delete-certificate" {
		t.Fatalf("仍必须执行 delete-certificate，实际 %v", steps)
	}
}

// 导出阶段的非 44 退出码（钥匙串被锁、权限不足）必须冒泡，不能当成「证书不在」——
// 当成不在就会跳过信任清理，留下 admin 域孤儿且无人知晓。
func TestRemoveCACertBubblesExportFailure(t *testing.T) {
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "find-certificate" {
			return []byte("SecKeychainCopySearchList: User interaction is not allowed."), &fakeExitError{code: 1}
		}
		return nil, nil
	})
	if err := RemoveCACertByFingerprint(context.Background(), "AA11BB22"); err == nil {
		t.Fatal("导出失败（非 44）必须冒泡")
	}
}

// parseSecurityFingerprints 直接测试：覆盖 ListOurCACerts 级别测试之外的输出形状边界。

func TestParseSecurityFingerprintsEmptyOutput(t *testing.T) {
	if got := parseSecurityFingerprints(""); len(got) != 0 {
		t.Fatalf("empty output should parse to no certs, got %#v", got)
	}
}

func TestParseSecurityFingerprintsMultipleCerts(t *testing.T) {
	got := parseSecurityFingerprints(fakeFindCertificateOutput)
	if len(got) != 2 {
		t.Fatalf("got %d certs, want 2: %#v", len(got), got)
	}
	for i, want := range []string{
		"556F94D1F23087CF7AA3EBD58348E53495DA3D04",
		"AA11BB22CC33DD44EE55FF66778899AABBCCDDEE",
	} {
		if got[i].FingerprintSHA1 != want {
			t.Fatalf("cert[%d].FingerprintSHA1 = %q, want %q", i, got[i].FingerprintSHA1, want)
		}
		if got[i].Keychain != "/Users/tester/Library/Keychains/login.keychain-db" {
			t.Fatalf("cert[%d].Keychain = %q", i, got[i].Keychain)
		}
	}
}

// 末尾没有 keychain 行（输出被截断，或最后一条记录恰好缺失该行）时，
// 仍应把已扫到的 SHA-1 计入结果，只是 Keychain 字段留空 —— 宁可多报一条
// 缺 keychain 信息的证书，也不能因为解析到一半就整条丢弃。
func TestParseSecurityFingerprintsTrailingRecordWithoutKeychainLine(t *testing.T) {
	output := "SHA-1 hash: 556F94D1F23087CF7AA3EBD58348E53495DA3D04\nSHA-256 hash: BD657EAC\n"
	got := parseSecurityFingerprints(output)
	if len(got) != 1 {
		t.Fatalf("got %d certs, want 1: %#v", len(got), got)
	}
	if got[0].FingerprintSHA1 != "556F94D1F23087CF7AA3EBD58348E53495DA3D04" {
		t.Fatalf("FingerprintSHA1 = %q", got[0].FingerprintSHA1)
	}
	if got[0].Keychain != "" {
		t.Fatalf("Keychain = %q, want empty", got[0].Keychain)
	}
}

type fakeExitError struct{ code int }

func (e *fakeExitError) Error() string { return "exit status" }
func (e *fakeExitError) ExitCode() int { return e.code }
