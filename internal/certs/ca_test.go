package certs

import (
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"
)

// newTestManager 在临时目录里生成一把本机 CA，等价于用户首次启动走的路径。
func newTestManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	manager, _, err := LoadOrCreateManager(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"))
	if err != nil {
		t.Fatalf("LoadOrCreateManager: %v", err)
	}
	return manager
}

// TestGeneratedCAConstraints 锁死本机 CA 的授权边界。
// 旧 CA 曾带 Code Signing / E-mail Protection EKU，在 Windows 的 LocalMachine\Root
// 里等于给持钥人一把伪造软件签名的钥匙，这里断言它不能再漂回去。
func TestGeneratedCAConstraints(t *testing.T) {
	ca := newTestManager(t).caCert

	if !ca.IsCA {
		t.Error("本机 CA 的 BasicConstraints CA 标志为 false")
	}
	if ca.MaxPathLen != 0 || !ca.MaxPathLenZero {
		t.Errorf("本机 CA 应为 pathlen:0，实际 MaxPathLen=%d MaxPathLenZero=%t", ca.MaxPathLen, ca.MaxPathLenZero)
	}
	if ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Error("本机 CA 缺少 KeyUsageCertSign")
	}
	// 断言「恰好一条 serverAuth」而不是「没有非 serverAuth 的」——后者在 EKU 被整个删掉
	// （即无限制）时会静默通过。
	if len(ca.ExtKeyUsage) != 1 || ca.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("本机 CA 的 EKU 应恰好是 serverAuth，实际 %v", ca.ExtKeyUsage)
	}
	if time.Now().After(ca.NotAfter) {
		t.Errorf("本机 CA 已过期于 %s", ca.NotAfter)
	}
}

// TestGeneratedCASignsRelayLeaf 验证本机 CA 能签出可被标准链校验接受的 cursor.sh 叶证书，
// 也就是 MITM 链路真正依赖的那条路径。
func TestGeneratedCASignsRelayLeaf(t *testing.T) {
	manager := newTestManager(t)

	const host = "api2.cursor.sh"
	pair, err := manager.CertificateForServerName(host)
	if err != nil {
		t.Fatalf("CertificateForServerName(%s): %v", host, err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(manager.caCert)
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{
		DNSName:   host,
		Roots:     roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("叶证书未能链到本机 CA: %v", err)
	}
}
