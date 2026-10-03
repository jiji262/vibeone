package certs

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadOrCreateManagerPersistsAndReusesInstallationCA(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")

	manager, certPEM, err := LoadOrCreateManager(certPath, keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateManager() error = %v", err)
	}
	if isLegacySharedCA(certPEM) {
		t.Fatal("generated CA reused the legacy shared certificate")
	}
	keyInfo, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat private key: %v", err)
	}
	if runtime.GOOS != "windows" && keyInfo.Mode().Perm() != 0o600 {
		t.Fatalf("private key mode = %o, want 600", keyInfo.Mode().Perm())
	}

	leaf, err := manager.CertificateForServerName("api2.cursor.sh")
	if err != nil {
		t.Fatalf("CertificateForServerName() error = %v", err)
	}
	ca := parseCertificatePEM(t, certPEM)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := leaf.Leaf.Verify(x509.VerifyOptions{DNSName: "api2.cursor.sh", Roots: roots}); err != nil {
		t.Fatalf("verify generated leaf: %v", err)
	}

	_, reusedCertPEM, err := LoadOrCreateManager(certPath, keyPath)
	if err != nil {
		t.Fatalf("second LoadOrCreateManager() error = %v", err)
	}
	if !bytes.Equal(certPEM, reusedCertPEM) {
		t.Fatal("installation CA changed between loads")
	}
}

func TestLoadOrCreateManagerCreatesUniqueCAsPerInstallation(t *testing.T) {
	firstDir := t.TempDir()
	secondDir := t.TempDir()
	_, firstCert, err := LoadOrCreateManager(filepath.Join(firstDir, "ca.crt"), filepath.Join(firstDir, "ca.key"))
	if err != nil {
		t.Fatalf("create first CA: %v", err)
	}
	_, secondCert, err := LoadOrCreateManager(filepath.Join(secondDir, "ca.crt"), filepath.Join(secondDir, "ca.key"))
	if err != nil {
		t.Fatalf("create second CA: %v", err)
	}
	if bytes.Equal(firstCert, secondCert) {
		t.Fatal("separate installations received the same CA certificate")
	}
}

func TestLoadOrCreateManagerReplacesLegacySharedCertificate(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")
	legacyCert, err := os.ReadFile(filepath.Join("testdata", "legacy_shared_ca.crt"))
	if err != nil {
		t.Fatalf("read legacy certificate fixture: %v", err)
	}
	if !isLegacySharedCA(legacyCert) {
		t.Fatal("legacy certificate fixture fingerprint changed")
	}
	if err := os.WriteFile(certPath, legacyCert, 0o644); err != nil {
		t.Fatalf("write legacy certificate: %v", err)
	}

	_, generatedCert, err := LoadOrCreateManager(certPath, keyPath)
	if err != nil {
		t.Fatalf("migrate legacy certificate: %v", err)
	}
	if bytes.Equal(legacyCert, generatedCert) || isLegacySharedCA(generatedCert) {
		t.Fatal("legacy shared certificate was not replaced")
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("generated private key missing: %v", err)
	}
}

func TestNewManagerFromPEMRejectsMismatchedKey(t *testing.T) {
	firstDir := t.TempDir()
	secondDir := t.TempDir()
	_, _, err := LoadOrCreateManager(filepath.Join(firstDir, "ca.crt"), filepath.Join(firstDir, "ca.key"))
	if err != nil {
		t.Fatalf("create first CA: %v", err)
	}
	_, _, err = LoadOrCreateManager(filepath.Join(secondDir, "ca.crt"), filepath.Join(secondDir, "ca.key"))
	if err != nil {
		t.Fatalf("create second CA: %v", err)
	}
	certPEM, _ := os.ReadFile(filepath.Join(firstDir, "ca.crt"))
	keyPEM, _ := os.ReadFile(filepath.Join(secondDir, "ca.key"))
	if _, err := NewManagerFromPEM(certPEM, keyPEM); err == nil {
		t.Fatal("NewManagerFromPEM() accepted a mismatched private key")
	}
}

func parseCertificatePEM(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("certificate PEM is invalid")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	return cert
}

// TestLoadOrCreateManagerReplacesLegacySharedRelayCertificate 覆盖本项目 2026-08-14 起
// 内置的那张早期自签根证书：它的私钥同样进过 git，必须被识别并轮换。
// 上游只认它自己那张 whistle 证书，漏掉这条我们的存量安装不会被轮换。
func TestLoadOrCreateManagerReplacesLegacySharedRelayCertificate(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")
	legacyCert, err := os.ReadFile(filepath.Join("testdata", legacySharedRelayCAFixture))
	if err != nil {
		t.Fatalf("read legacy certificate fixture: %v", err)
	}
	if !isLegacySharedCA(legacyCert) {
		t.Fatal("legacy shared relay certificate fixture fingerprint changed")
	}
	if err := os.WriteFile(certPath, legacyCert, 0o644); err != nil {
		t.Fatalf("write legacy certificate: %v", err)
	}

	_, generatedCert, err := LoadOrCreateManager(certPath, keyPath)
	if err != nil {
		t.Fatalf("migrate legacy certificate: %v", err)
	}
	if isLegacySharedCA(generatedCert) {
		t.Fatal("legacy shared relay certificate was not replaced")
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("generated private key missing: %v", err)
	}
}

// TestLoadOrCreateManagerRecoversFromCertificateWithoutKey 覆盖存量用户的升级路径：
// 旧版本只往 data/ 写过 ca.crt，从来没有 ca.key。这种情况必须重新生成而不是启动失败
// ——上游原版在这里返回 "installation CA is incomplete" 并让应用起不来。
func TestLoadOrCreateManagerRecoversFromCertificateWithoutKey(t *testing.T) {
	seedDir := t.TempDir()
	_, unknownCert, err := LoadOrCreateManager(filepath.Join(seedDir, "ca.crt"), filepath.Join(seedDir, "ca.key"))
	if err != nil {
		t.Fatalf("seed CA: %v", err)
	}

	dir := t.TempDir()
	certPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")
	if err := os.WriteFile(certPath, unknownCert, 0o644); err != nil {
		t.Fatalf("write orphan certificate: %v", err)
	}

	_, generatedCert, err := LoadOrCreateManager(certPath, keyPath)
	if err != nil {
		t.Fatalf("recover from certificate without key: %v", err)
	}
	if bytes.Equal(unknownCert, generatedCert) {
		t.Fatal("orphan certificate was reused without its private key")
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("generated private key missing: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("generated private key permissions = %o, want 600", info.Mode().Perm())
	}
}

// TestGeneratedCAUsesVibeOneSubject 锁住品牌 subject，避免整取上游文件时
// 悄悄漂回上游的 CA 主题（它会显示在用户的系统钥匙串里）。
func TestGeneratedCAUsesVibeOneSubject(t *testing.T) {
	dir := t.TempDir()
	_, certPEM, err := LoadOrCreateManager(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"))
	if err != nil {
		t.Fatalf("LoadOrCreateManager: %v", err)
	}
	cert := parseCertificatePEM(t, certPEM)
	if got, want := cert.Subject.CommonName, "VibeOne Local Relay CA"; got != want {
		t.Fatalf("CA CommonName = %q, want %q", got, want)
	}
	if len(cert.Subject.Organization) != 1 || cert.Subject.Organization[0] != "VibeOne" {
		t.Fatalf("CA Organization = %v, want [VibeOne]", cert.Subject.Organization)
	}
}

// 存量 CA 损坏时以前直接让应用起不来，用户只能手工删文件。
// 现在改名留证并重签一份，启动照常。
func TestLoadOrCreateManagerQuarantinesCorruptCA(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")
	if err := os.WriteFile(certPath, []byte("-----BEGIN CERTIFICATE-----\nnot a cert\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte("garbage private key"), 0o600); err != nil {
		t.Fatal(err)
	}

	manager, certPEM, err := LoadOrCreateManager(certPath, keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateManager() error = %v, want recovery from a corrupt CA", err)
	}
	if manager == nil || len(certPEM) == 0 {
		t.Fatal("corrupt CA recovery produced no usable manager")
	}
	if _, err := manager.CertificateForServerName("api2.cursor.sh"); err != nil {
		t.Fatalf("regenerated CA cannot sign leaves: %v", err)
	}
	if current, readErr := os.ReadFile(certPath); readErr != nil || !bytes.Equal(current, certPEM) {
		t.Fatalf("regenerated CA was not persisted: %v", readErr)
	}

	quarantined := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if name := entry.Name(); strings.Contains(name, ".corrupt-") {
			quarantined[strings.SplitN(name, ".corrupt-", 2)[0]] = true
		}
	}
	if !quarantined["ca.crt"] || !quarantined["ca.key"] {
		t.Fatalf("quarantined files = %v, want both the certificate and the key preserved", quarantined)
	}
}
