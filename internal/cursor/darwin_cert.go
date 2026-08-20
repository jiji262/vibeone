//go:build darwin

package cursor

import (
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"cursor/internal/certs"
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
//
// 按 brief 本应随 ListOurCACerts/InstallCACert 一起删除，被 internal/client/cursor.go
// 在 Task 7 拆分 ApplyCursorSettings 之前仍在调用；现在删除会让 go build ./... 断
// （internal/client 是本任务范围外的文件，不应擅自改）。Task 7 落地并切换调用方之后
// 应随之删除 EnsureCACertInstalled、installCACertToDarwinKeychain、isCACertInstalled。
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

// darwinSecurityItemNotFound 是 security 找不到匹配条目时的退出码（errSecItemNotFound）。
// 只有这个码代表「空集」；其余非零码都是真实故障，必须冒泡。
const darwinSecurityItemNotFound = 44

// PlatformSupportsCAInstall 报告当前平台能否自动安装 CA。
func PlatformSupportsCAInstall() bool { return true }

// ListOurCACerts 按 Subject CN 枚举登录钥匙串里所有属于我们的 CA。
//
// 这是判定 Trusted 与孤儿残留的唯一原语。不要用 security verify-cert 代替：
// 实测它对「未安装但与已安装证书同 Subject」的证书返回成功（链构建按名字找锚点），
// 而 CA 轮换恰恰产生一串同 Subject 的证书 —— 那正是我们要检出的失败模式。
func ListOurCACerts(ctx context.Context) ([]InstalledCACert, error) {
	out, err := runCommand(ctx, darwinSecurityExe,
		"find-certificate", "-a", "-Z", "-c", certs.CASubjectCommonName, darwinLoginKeychainName)
	if err != nil {
		// security 找不到匹配条目时以 44（errSecItemNotFound）退出，那是空集不是故障。
		// 其余非零退出码（权限不足、登录钥匙串被锁、MDM 限制）必须冒泡：
		// 把它们一律当成空集，会让上层判成 Trusted=false 并静默关闭 Cursor 接管，
		// 而 spec §2.2 的 ProbeFailed 分支正是为这种情况设计的——吞掉错误等于让那一支永远走不到。
		var exitErr interface{ ExitCode() int }
		if errors.As(err, &exitErr) && exitErr.ExitCode() == darwinSecurityItemNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("枚举 macOS 登录钥匙串失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return parseSecurityFingerprints(string(out)), nil
}

// parseSecurityFingerprints 解析 `security find-certificate -a -Z` 的文本输出。
//
// 每张证书是一段 "SHA-1 hash:" 打头、"keychain:" 收尾的记录；两者之间还有
// SHA-256 hash 等我们不需要的行，逐行扫描只认这两个前缀即可。
func parseSecurityFingerprints(output string) []InstalledCACert {
	var found []InstalledCACert
	var pending string
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "SHA-1 hash:"):
			pending = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "SHA-1 hash:")))
		case strings.HasPrefix(line, "keychain:") && pending != "":
			found = append(found, InstalledCACert{
				FingerprintSHA1: pending,
				Keychain:        strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "keychain:")), `"`),
			})
			pending = ""
		}
	}
	if pending != "" {
		found = append(found, InstalledCACert{FingerprintSHA1: pending})
	}
	return found
}

// RemoveCACertByFingerprint 从登录钥匙串删除指定指纹的证书。
//
// 必须两步：只做 delete-certificate 会在 admin 域留下孤儿信任条目，
// 而 find-certificate 查不到它 —— 状态显示 missing 但系统仍带残留。
func RemoveCACertByFingerprint(ctx context.Context, sha1Fingerprint string) error {
	if out, err := runCommand(ctx, darwinSecurityExe,
		"remove-trusted-cert", "-d", "-Z", sha1Fingerprint); err != nil {
		logger.Infof("removeCACertByFingerprint: remove-trusted-cert 失败（可能本就没有信任设置）fingerprint=%s err=%v out=%s",
			sha1Fingerprint, err, strings.TrimSpace(string(out)))
	}
	out, err := runCommand(ctx, darwinSecurityExe,
		"delete-certificate", "-Z", sha1Fingerprint, "-t", darwinLoginKeychainName)
	if err != nil {
		return fmt.Errorf("从 macOS 登录钥匙串删除证书 %s 失败: %w: %s", sha1Fingerprint, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// InstallCACert 无条件执行 add-trusted-cert。
//
// 不做「已安装就跳过」的短路：证书在钥匙串但信任被用户改成「永不信任」时，
// 短路会让重装永远不发生，用户侧表现为 Cursor 永远 TLS 失败而应用显示已安装。
func InstallCACert(ctx context.Context, certPEM []byte, certPath string) error {
	fingerprint, err := getCertSHA1Fingerprint(certPEM)
	if err != nil {
		logger.Infof("installCACert: 无法计算指纹，仍继续安装 err=%v", err)
	}
	logger.Infof("installCACert: installing cert into login keychain, path=%s fingerprint=%s", certPath, fingerprint)
	out, err := runCommand(ctx, darwinSecurityExe,
		"add-trusted-cert", "-d", "-r", "trustRoot", "-p", "ssl", "-k", darwinLoginKeychainName, certPath)
	if err != nil {
		return fmt.Errorf("安装 CA 到 macOS 登录钥匙串失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
