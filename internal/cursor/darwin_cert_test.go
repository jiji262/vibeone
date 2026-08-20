//go:build darwin

package cursor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// security find-certificate -a -Z -c "<CN>" 的真实输出形状（本机实测截取）。
const fakeFindCertificateOutput = `SHA-1 hash: 556F94D1F23087CF7AA3EBD58348E53495DA3D04
SHA-256 hash: BD657EACBB7CA68359ACE1D3591419C26BC38000000000000000000000000000
keychain: "/Users/tester/Library/Keychains/login.keychain-db"
    "labl"<blob>="CursorHub Local Relay CA"
SHA-1 hash: AA11BB22CC33DD44EE55FF66778899AABBCCDDEE
SHA-256 hash: 1111111111111111111111111111111111111111111111111111111111111111
keychain: "/Users/tester/Library/Keychains/login.keychain-db"
    "labl"<blob>="CursorHub Local Relay CA"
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

	certs, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	if len(certs) != 2 {
		t.Fatalf("got %d certs, want 2: %#v", len(certs), certs)
	}
	if certs[0].FingerprintSHA1 != "556F94D1F23087CF7AA3EBD58348E53495DA3D04" {
		t.Fatalf("first fingerprint = %q", certs[0].FingerprintSHA1)
	}
	if certs[1].FingerprintSHA1 != "AA11BB22CC33DD44EE55FF66778899AABBCCDDEE" {
		t.Fatalf("second fingerprint = %q", certs[1].FingerprintSHA1)
	}
}

// 一张都没有时 security 退出码非零，这不是错误，是「空集」。
func TestListOurCACertsTreatsNotFoundAsEmpty(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n"),
			&fakeExitError{code: 44}
	})
	certs, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("空集不应返回错误: %v", err)
	}
	if len(certs) != 0 {
		t.Fatalf("want empty, got %#v", certs)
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

func TestRemoveCACertByFingerprintIssuesBothSteps(t *testing.T) {
	var steps []string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		steps = append(steps, args[0])
		return nil, nil
	})
	if err := RemoveCACertByFingerprint(context.Background(), "AA11BB22"); err != nil {
		t.Fatalf("RemoveCACertByFingerprint: %v", err)
	}
	want := []string{"remove-trusted-cert", "delete-certificate"}
	if len(steps) != 2 || steps[0] != want[0] || steps[1] != want[1] {
		t.Fatalf("steps = %v, want %v（只做 delete-certificate 会留 admin 域孤儿信任条目）", steps, want)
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
