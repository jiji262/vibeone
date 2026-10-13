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

	"cursor/internal/logger"
)

const (
	darwinSecurityExe       = "security"
	darwinLoginKeychainName = "login.keychain-db"
)

// legacySharedCASHA1s 与 certs.legacySharedCASHA256s 一一对应，按 SHA-1 列出所有
// 曾随二进制分发、私钥已进 git 的根证书，升级后要从登录钥匙串里逐个清掉。
//
// 这些指纹是历史事实，与项目命名无关：删掉任何一条都会让泄露私钥的历史根证书
// 不再被识别与清理，故只增不减。
//
//	C14B…1FC0  上游内置的共享 whistle CA（本项目 2026-08-05..08-14 也在用）
//	91D5…F9A1  本项目早期自签的根证书（2026-08-14 起）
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

func isCACertFingerprintInstalled(ctx context.Context, fingerprint string) (bool, error) {
	out, err := runCommand(ctx, darwinSecurityExe, "find-certificate", "-a", "-Z", darwinLoginKeychainName)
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
	ctx := context.Background()
	for _, fingerprint := range legacySharedCASHA1s {
		installed, err := isCACertFingerprintInstalled(ctx, fingerprint)
		if err != nil {
			return fmt.Errorf("检查旧版共享 CA 失败: %w", err)
		}
		if !installed {
			continue
		}
		out, err := runCommand(
			ctx,
			darwinSecurityExe,
			"delete-certificate",
			"-Z", fingerprint,
			"-t",
			darwinLoginKeychainName,
		)
		if err != nil {
			return fmt.Errorf("从 macOS 登录钥匙串删除旧版共享 CA %s 失败: %w: %s", fingerprint, err, strings.TrimSpace(string(out)))
		}
		installed, err = isCACertFingerprintInstalled(ctx, fingerprint)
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

// InstalledLegacySharedCAs 返回仍在信任库里的、私钥已泄露的旧共享 CA 指纹。
func InstalledLegacySharedCAs(ctx context.Context) []string {
	var found []string
	for _, fingerprint := range legacySharedCASHA1s {
		installed, err := isCACertFingerprintInstalled(ctx, fingerprint)
		if err != nil {
			continue
		}
		if installed {
			found = append(found, fingerprint)
		}
	}
	return found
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
func ListOurCACerts(ctx context.Context, currentCommonNames ...string) ([]InstalledCACert, error) {
	var found []InstalledCACert
	seen := make(map[string]bool)
	for _, name := range caSubjectCommonNames(currentCommonNames) {
		out, err := runCommand(ctx, darwinSecurityExe,
			"find-certificate", "-a", "-Z", "-c", name, darwinLoginKeychainName)
		if err != nil {
			// 只有 errSecItemNotFound 是空集，权限等故障不能伪装成未安装。
			var exitErr interface{ ExitCode() int }
			if errors.As(err, &exitErr) && exitErr.ExitCode() == darwinSecurityItemNotFound {
				continue
			}
			return nil, fmt.Errorf("枚举 macOS 登录钥匙串失败: %w: %s", err, strings.TrimSpace(string(out)))
		}
		for _, item := range parseSecurityFingerprints(string(out)) {
			if !seen[item.FingerprintSHA1] {
				seen[item.FingerprintSHA1] = true
				found = append(found, item)
			}
		}
	}
	return found, nil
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
	if err := removeTrustSettings(ctx, sha1Fingerprint); err != nil {
		return err
	}
	out, err := runCommand(ctx, darwinSecurityExe,
		"delete-certificate", "-Z", sha1Fingerprint, "-t", darwinLoginKeychainName)
	if err != nil {
		return fmt.Errorf("从 macOS 登录钥匙串删除证书 %s 失败: %w: %s", sha1Fingerprint, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// removeTrustSettings 清掉 admin 域的信任设置（InstallCACert 用 add-trusted-cert -d
// 写入的那条），是 RemoveCACertByFingerprint 的第一步。
//
// remove-trusted-cert 的入参只有 [-d] certFile —— 它不接受 -Z，所以先按指纹把证书
// 导出成临时文件再传路径。
//
// 错误分级是刻意的，也是上一版能潜伏至今的根因：合并输出里含 "Usage:" 说明我们
// 调用方式错了（参数非法），必须冒泡；把这种错误一并降级成 Infof，等于让「第一步
// 100% 失败」永远无人察觉。其余失败仍视为「本就没有信任设置」，属正常情况。
func removeTrustSettings(ctx context.Context, sha1Fingerprint string) error {
	certPEM, err := exportCertPEMByFingerprint(ctx, sha1Fingerprint)
	if errors.Is(err, errCertNotInKeychain) {
		logger.Infof("removeCACertByFingerprint: 证书不在登录钥匙串，跳过 remove-trusted-cert fingerprint=%s", sha1Fingerprint)
		return nil
	}
	if err != nil {
		return err
	}
	certPath, cleanup, err := writeTempCert(certPEM)
	if err != nil {
		return err
	}
	defer cleanup()

	out, runErr := runCommand(ctx, darwinSecurityExe, "remove-trusted-cert", "-d", certPath)
	if runErr == nil {
		return nil
	}
	if strings.Contains(string(out), "Usage:") {
		return fmt.Errorf("remove-trusted-cert 调用方式错误（证书 %s）: %w: %s",
			sha1Fingerprint, runErr, strings.TrimSpace(string(out)))
	}
	logger.Infof("removeCACertByFingerprint: remove-trusted-cert 失败（可能本就没有信任设置）fingerprint=%s err=%v out=%s",
		sha1Fingerprint, runErr, strings.TrimSpace(string(out)))
	return nil
}

// ApplyTrustChanges 在 macOS 上仍然逐个执行 —— 结构上合并不了，别再试。
//
// 实测：security remove-trusted-cert 的入参是 [-d] certFile，一次只接受**一个**
// 证书文件；传两个直接 exit 2 并打印 usage。delete-certificate 同理只认单个 -Z。
// 所以 N 张残留就是 N 次调用。这在 macOS 上不构成 UAC 那样的体验问题：登录钥匙串
// 的删除与写入不弹系统授权框，合并的收益只在 Windows。
//
// 清理失败是否算整体失败要看有没有「装好了」兜底，与 Windows 侧
// buildTrustChangeScript 的哨兵码语义对称：
//   - 变更集里带安装（InstallCertPath 非空）：清理失败只记日志、不进返回值——
//     后果是留下孤儿（状态 needs_attention，用户可再点一次），而并进返回值
//     会让一次清理失败连带跳过安装后的代理设置写入。
//   - 纯清理变更集（移除操作，没有安装目标）：没有「装好了」可以兜底，
//     清理失败就是这次操作唯一的结果，必须冒泡——不然用户点「移除证书」后
//     证书其实还在信任库里，界面却提示「已移除」。
func ApplyTrustChanges(ctx context.Context, change TrustChangeSet) error {
	var firstCleanupErr error
	for _, fingerprint := range change.RemoveFingerprints {
		if err := RemoveCACertByFingerprint(ctx, fingerprint); err != nil {
			logger.Errorf("移除残留证书失败 fingerprint=%s err=%v", fingerprint, err)
			if firstCleanupErr == nil {
				firstCleanupErr = err
			}
		}
	}
	if change.InstallCertPath == "" {
		return firstCleanupErr
	}
	return InstallCACert(ctx, change.InstallCertPEM, change.InstallCertPath)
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
