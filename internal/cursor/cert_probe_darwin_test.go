//go:build darwin

package cursor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProbeRealKeychainRoundTrip 是 env-gated 真机往返测试：install → 校验 → remove → 校验。
//
// 默认跳过。启用：CURSORHUB_PROBE_CERT=1 go test ./internal/cursor/ -run TestProbeRealKeychain -v
//
// 它会真的动本机登录钥匙串并弹出授权框，所以：
//   - 必须用一次性生成的自签证书，绝不能用应用的真实 CA
//   - 必须 t.Cleanup 收尾删除，即使断言失败也要删
//   - 绝不能在 CI 或无人值守环境跑
//
// 存在的理由见 docs/spec/common-mistakes.md「用 fake 命令测系统集成，真机路径从未跑过」：
// fake-command 单测只能覆盖编排顺序，覆盖不了 security 对入参的真实约束。
func TestProbeRealKeychainRoundTrip(t *testing.T) {
	if os.Getenv("CURSORHUB_PROBE_CERT") != "1" {
		t.Skip("set CURSORHUB_PROBE_CERT=1 to run（会动真实钥匙串并弹授权框）")
	}

	dir := t.TempDir()
	certPath := filepath.Join(dir, "probe-ca.crt")
	keyPath := filepath.Join(dir, "probe-ca.key")
	gen := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048",
		"-keyout", keyPath, "-out", certPath, "-days", "1", "-nodes",
		"-subj", "/CN=CursorHub Probe DO NOT TRUST")
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("生成探针证书失败: %v: %s", err, out)
	}
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read probe cert: %v", err)
	}
	fingerprint, err := getCertSHA1Fingerprint(certPEM)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}

	// 无论断言是否失败都要清理，绝不能在开发机上留下探针证书。
	t.Cleanup(func() {
		if err := RemoveCACertByFingerprint(context.Background(), fingerprint); err != nil {
			t.Errorf("清理探针证书失败，请手动执行: security delete-certificate -Z %s -t login.keychain-db（err=%v）",
				fingerprint, err)
		}
	})

	ctx := context.Background()
	if err := InstallCACert(ctx, certPEM, certPath); err != nil {
		t.Fatalf("InstallCACert: %v", err)
	}
	installed, err := isCACertFingerprintInstalled(ctx, fingerprint)
	if err != nil || !installed {
		t.Fatalf("安装后应能查到: installed=%v err=%v", installed, err)
	}

	if err := RemoveCACertByFingerprint(ctx, fingerprint); err != nil {
		t.Fatalf("RemoveCACertByFingerprint: %v", err)
	}
	installed, err = isCACertFingerprintInstalled(ctx, fingerprint)
	if err != nil {
		t.Fatalf("移除后探测失败: %v", err)
	}
	if installed {
		t.Fatal("移除后仍能查到证书")
	}
	// 信任设置也必须清干净：只做 delete-certificate 会在 admin 域留孤儿。
	out, err := exec.Command("security", "dump-trust-settings", "-d").CombinedOutput()
	if err == nil && strings.Contains(string(out), "CursorHub Probe") {
		t.Fatal("admin 域仍留有探针证书的信任设置 —— remove-trusted-cert 未生效")
	}
}
