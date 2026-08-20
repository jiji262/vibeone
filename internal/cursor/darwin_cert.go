//go:build darwin

package cursor

import (
	"context"
	"crypto/sha1"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"

	"cursor/internal/logger"
)

const (
	darwinSecurityExe       = "security"
	darwinLoginKeychainName = "login.keychain-db"
)

// legacySharedCASHA1s 与 certs.legacySharedCASHA256s 一一对应，按 SHA-1 列出所有
// 曾随二进制分发、私钥已进 git 的根证书，升级后要从登录钥匙串里逐个清掉。
//
//	C14B…1FC0  whistle CA（上游内置，本项目 2026-08-05..08-14 也在用）
//	91D5…F9A1  CursorHub Local Relay CA（2026-08-14 起）
//
// 新生成的本机 CA 每台机器指纹都不同，绝不会撞进这张表。
var legacySharedCASHA1s = []string{
	"C14B7488C5AB83F098BEB2603F1135595A381FC0",
	"91D513898BAB438BCF1CA9971F1082CFE54BF9A1",
}

func getCertSHA1Fingerprint(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", fmt.Errorf("无法解析证书 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("解析证书失败: %w", err)
	}
	fingerprint := fmt.Sprintf("%X", sha1.Sum(cert.Raw))
	return fingerprint, nil
}

func isCACertInstalled(certPEM []byte) (bool, error) {
	fingerprint, err := getCertSHA1Fingerprint(certPEM)
	if err != nil {
		return false, fmt.Errorf("获取证书指纹失败: %w", err)
	}
	return isCACertFingerprintInstalled(fingerprint)
}

func isCACertFingerprintInstalled(fingerprint string) (bool, error) {
	out, err := runCommand(context.Background(), darwinSecurityExe, "find-certificate", "-a", "-Z", darwinLoginKeychainName)
	if err != nil {
		return false, fmt.Errorf("检查 macOS 登录钥匙串失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	installed := strings.Contains(strings.ToUpper(string(out)), fingerprint)
	if installed {
		logger.Infof("isCACertInstalled: cert found in macOS login keychain, fingerprint=%s", fingerprint)
	} else {
		logger.Infof("isCACertInstalled: cert not found in macOS login keychain, fingerprint=%s", fingerprint)
	}
	return installed, nil
}

// EnsureLegacySharedCACertRemoved removes the compromised CA shipped by older versions.
func EnsureLegacySharedCACertRemoved() error {
	for _, fingerprint := range legacySharedCASHA1s {
		installed, err := isCACertFingerprintInstalled(fingerprint)
		if err != nil {
			return fmt.Errorf("检查旧版共享 CA 失败: %w", err)
		}
		if !installed {
			continue
		}
		out, err := runCommand(
			context.Background(),
			darwinSecurityExe,
			"delete-certificate",
			"-Z", fingerprint,
			"-t",
			darwinLoginKeychainName,
		)
		if err != nil {
			return fmt.Errorf("从 macOS 登录钥匙串删除旧版共享 CA %s 失败: %w: %s", fingerprint, err, strings.TrimSpace(string(out)))
		}
		installed, err = isCACertFingerprintInstalled(fingerprint)
		if err != nil {
			return fmt.Errorf("验证旧版共享 CA 删除状态失败: %w", err)
		}
		if installed {
			return fmt.Errorf("删除命令已执行，但 macOS 登录钥匙串中仍存在旧版共享 CA %s", fingerprint)
		}
		logger.Infof("ensureLegacySharedCACertRemoved: legacy shared CA %s removed from macOS login keychain", fingerprint)
	}
	return nil
}

func installCACertToDarwinKeychain(certPEM []byte, certPath string) error {
	fingerprint, err := getCertSHA1Fingerprint(certPEM)
	if err != nil {
		return fmt.Errorf("获取证书指纹失败: %w", err)
	}

	logger.Infof("installCACertToDarwinKeychain: installing cert into login keychain, path=%s fingerprint=%s", certPath, fingerprint)
	out, err := runCommand(
		context.Background(),
		darwinSecurityExe,
		"add-trusted-cert",
		"-d",
		"-r", "trustRoot",
		"-p", "ssl",
		"-k", darwinLoginKeychainName,
		certPath,
	)
	if err != nil {
		return fmt.Errorf("安装 CA 到 macOS 登录钥匙串失败: %w: %s", err, strings.TrimSpace(string(out)))
	}

	installed, err := isCACertInstalled(certPEM)
	if err != nil {
		return fmt.Errorf("验证 macOS 证书安装状态失败: %w", err)
	}
	if !installed {
		return fmt.Errorf("证书导入命令已执行，但 macOS 登录钥匙串中未找到证书")
	}

	logger.Infof("installCACertToDarwinKeychain: cert installed successfully, fingerprint=%s", fingerprint)
	return nil
}

// EnsureCACertInstalled 确保 CA 证书已安装到 macOS 登录钥匙串。
func EnsureCACertInstalled(certPEM []byte, certPath string) error {
	installed, err := isCACertInstalled(certPEM)
	if err != nil {
		return fmt.Errorf("检查 macOS 证书安装状态失败: %w", err)
	}
	if installed {
		logger.Infof("ensureCACertInstalled: cert already installed in macOS login keychain, skipping")
		return nil
	}

	logger.Infof("ensureCACertInstalled: cert not installed in macOS login keychain, installing...")
	return installCACertToDarwinKeychain(certPEM, certPath)
}
