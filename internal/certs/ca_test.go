package certs

import (
	"crypto/x509"
	"testing"
	"time"
)

// TestEmbeddedCAConstraints 锁死内置 CA 的授权边界。
// 旧 CA 曾带 Code Signing / E-mail Protection EKU，在 Windows 的 LocalMachine\Root
// 里等于给持钥人一把伪造软件签名的钥匙，这里断言它不能再漂回去。
func TestEmbeddedCAConstraints(t *testing.T) {
	manager, err := NewEmbeddedManager()
	if err != nil {
		t.Fatalf("NewEmbeddedManager: %v", err)
	}
	ca := manager.caCert

	if !ca.IsCA {
		t.Error("内置 CA 的 BasicConstraints CA 标志为 false")
	}
	if ca.MaxPathLen != 0 || !ca.MaxPathLenZero {
		t.Errorf("内置 CA 应为 pathlen:0，实际 MaxPathLen=%d MaxPathLenZero=%t", ca.MaxPathLen, ca.MaxPathLenZero)
	}
	if ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Error("内置 CA 缺少 KeyUsageCertSign")
	}
	for _, usage := range ca.ExtKeyUsage {
		if usage != x509.ExtKeyUsageServerAuth {
			t.Errorf("内置 CA 出现非 serverAuth 的 EKU: %v", usage)
		}
	}
	if time.Now().After(ca.NotAfter) {
		t.Errorf("内置 CA 已过期于 %s", ca.NotAfter)
	}
}

// TestEmbeddedCASignsRelayLeaf 验证内置 CA 能签出可被标准链校验接受的 cursor.sh 叶证书，
// 也就是 MITM 链路真正依赖的那条路径。
func TestEmbeddedCASignsRelayLeaf(t *testing.T) {
	manager, err := NewEmbeddedManager()
	if err != nil {
		t.Fatalf("NewEmbeddedManager: %v", err)
	}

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
		t.Fatalf("叶证书未能链到内置 CA: %v", err)
	}
}
