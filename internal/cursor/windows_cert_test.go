//go:build windows

package cursor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// certutil -store Root 的输出形状（截取）：每张证书一段，指纹在 "Cert Hash(sha1):" 行。
const fakeCertutilStoreOutput = `================ Certificate 12 ================
Subject: CN=CursorHub Local Relay CA, OU=Local Relay, O=CursorHub
Cert Hash(sha1): 556f94d1f23087cf7aa3ebd58348e53495da3d04
================ Certificate 13 ================
Subject: CN=Some Other Root
Cert Hash(sha1): ffffffffffffffffffffffffffffffffffffffff
================ Certificate 14 ================
Subject: CN=CursorHub Local Relay CA, OU=Local Relay, O=CursorHub
Cert Hash(sha1): aa11bb22cc33dd44ee55ff66778899aabbccddee
`

func TestListOurCACertsFiltersBySubject(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte(fakeCertutilStoreOutput), nil
	})
	got, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 CursorHub certs, got %d: %#v", len(got), got)
	}
	if got[0].FingerprintSHA1 != "556F94D1F23087CF7AA3EBD58348E53495DA3D04" {
		t.Fatalf("指纹必须归一化成大写: %q", got[0].FingerprintSHA1)
	}
}

// certutil -store Root 枚举的是整个存储（永远非空），任何非零退出都是真实故障。
// 把它当成空集会让上层判成 Trusted=false 并静默关闭 Cursor 接管。
func TestListOurCACertsPropagatesCertutilFailure(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("CertUtil: -store command FAILED: 0x80070005 (Access is denied)"), &fakeExitError{code: 1}
	})
	if _, err := ListOurCACerts(context.Background()); err == nil {
		t.Fatal("certutil 非零退出必须冒泡，不能当成空集")
	}
}

// 存储里没有我们的证书时，命令成功退出、输出里只有别人的根 —— 这才是真正的空集。
func TestListOurCACertsReturnsEmptyWhenNoneOfOurs(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("================ Certificate 0 ================\nSubject: CN=Microsoft Root\nCert Hash(sha1): 1111111111111111111111111111111111111111\n"), nil
	})
	got, err := ListOurCACerts(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("want empty+nil, got %#v / %v", got, err)
	}
}

// 用户在 UAC 弹框点取消 → 1223。必须能被上层识别成「未完成」而不是「失败」。
func TestInstallCACertReportsUserCancel(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, &fakeExitError{code: windowsUserCancelCode}
	})
	err := InstallCACert(context.Background(), []byte("unused"), `C:\ca.crt`)
	if !errors.Is(err, ErrTrustAuthorizationDeclined) {
		t.Fatalf("want ErrTrustAuthorizationDeclined, got %v", err)
	}
}

func TestInstallCACertPropagatesRealFailure(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("access denied"), &fakeExitError{code: 5}
	})
	err := InstallCACert(context.Background(), []byte("unused"), `C:\ca.crt`)
	if err == nil || errors.Is(err, ErrTrustAuthorizationDeclined) {
		t.Fatalf("退出码 5 不是用户取消: %v", err)
	}
	if !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("原始输出应被带上: %v", err)
	}
}

type fakeExitError struct{ code int }

func (e *fakeExitError) Error() string { return "exit status" }
func (e *fakeExitError) ExitCode() int { return e.code }
