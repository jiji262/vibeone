package certs

import (
	"os"
	"path/filepath"
	"testing"
)

// legacySharedRelayCAFixture 是本项目 2026-08-14 起内置、私钥已泄露的那张根证书。
// 文件名与产品改名无关，字节永远不许重新生成——它就是那张历史证书本身。
const legacySharedRelayCAFixture = "legacy_shared_relay_ca.crt"

// 两张 testdata 证书的 SHA-256 是已知定值，用它们锁死指纹算法与大小写格式。
func TestFingerprintSHA256MatchesKnownValues(t *testing.T) {
	cases := map[string]string{
		"legacy_shared_ca.crt":     "836E6BB84F6C3E63316DBB4EC257223AF09F7490E7AAE09030B8515ED61EE9FF",
		legacySharedRelayCAFixture: "D12446E8A6D5D4431F43C47E9186B172F3677D89C918BF1D2963A76046FE120C",
	}
	for name, want := range cases {
		pemBytes, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		got, err := FingerprintSHA256(pemBytes)
		if err != nil {
			t.Fatalf("FingerprintSHA256(%s): %v", name, err)
		}
		if got != want {
			t.Fatalf("%s fingerprint = %q, want %q", name, got, want)
		}
	}
}

// 指纹必须 over cert.Raw，不能 over PEM 文本：
// internal/cursor/settings.go:54 就是对 PEM 文本做的哈希，数值不同，混用会静默出错。
func TestFingerprintSHA256IsOverDERNotPEM(t *testing.T) {
	pemBytes, err := os.ReadFile(filepath.Join("testdata", "legacy_shared_ca.crt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	withExtraNewline := append(append([]byte(nil), pemBytes...), '\n')
	a, err := FingerprintSHA256(pemBytes)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	b, err := FingerprintSHA256(withExtraNewline)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if a != b {
		t.Fatalf("PEM 文本变化不应改变指纹：%q vs %q", a, b)
	}
}

func TestFingerprintSHA256RejectsGarbage(t *testing.T) {
	if _, err := FingerprintSHA256([]byte("not a pem")); err == nil {
		t.Fatal("expected error for non-PEM input")
	}
}

func TestCASubjectCommonNameMatchesGeneratedCA(t *testing.T) {
	dir := t.TempDir()
	_, certPEM, err := LoadOrCreateManager(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"))
	if err != nil {
		t.Fatalf("LoadOrCreateManager: %v", err)
	}
	cert := parseCertificatePEM(t, certPEM)
	if cert.Subject.CommonName != CASubjectCommonName {
		t.Fatalf("生成的 CA CN = %q，与常量 %q 不一致", cert.Subject.CommonName, CASubjectCommonName)
	}
}

func TestSubjectCommonNameReadsPersistedCertificate(t *testing.T) {
	certPEM, err := os.ReadFile(filepath.Join("testdata", legacySharedRelayCAFixture))
	if err != nil {
		t.Fatal(err)
	}
	want := parseCertificatePEM(t, certPEM).Subject.CommonName
	if want == CASubjectCommonName {
		t.Fatal("fixture must have a different CN from newly generated CAs")
	}
	got, err := SubjectCommonName(certPEM)
	if err != nil || got != want {
		t.Fatalf("SubjectCommonName = %q, %v; want actual persisted CN %q", got, err, want)
	}
}

func TestSubjectCommonNameRejectsInvalidCertificate(t *testing.T) {
	for _, input := range []string{"not a pem", "-----BEGIN CERTIFICATE-----\nYWJj\n-----END CERTIFICATE-----"} {
		if _, err := SubjectCommonName([]byte(input)); err == nil {
			t.Fatal("invalid certificate must fail")
		}
	}
}
