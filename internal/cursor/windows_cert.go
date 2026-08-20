//go:build windows

package cursor

import (
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"

	"cursor/internal/certs"
	"cursor/internal/logger"
)

const (
	windowsRootStoreName  = "Root"
	windowsCertutilExe    = "certutil.exe"
	windowsPowerShellExe  = "powershell.exe"
	windowsUserCancelCode = 1223
)

// legacySharedCASHA1s 与 certs.legacySharedCASHA256s 一一对应，按 SHA-1 列出所有
// 曾随二进制分发、私钥已进 git 的根证书，升级后要从系统信任存储里逐个清掉。
//
//	C14B…1FC0  whistle CA（上游内置，本项目 2026-08-05..08-14 也在用）
//	91D5…F9A1  CursorHub Local Relay CA（2026-08-14 起）
//
// 新生成的本机 CA 每台机器指纹都不同，绝不会撞进这张表。
var legacySharedCASHA1s = []string{
	"C14B7488C5AB83F098BEB2603F1135595A381FC0",
	"91D513898BAB438BCF1CA9971F1082CFE54BF9A1",
}

// getCertThumbprint 获取证书的SHA1指纹，用于唯一标识证书
func getCertThumbprint(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", fmt.Errorf("无法解析证书 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("解析证书失败: %w", err)
	}
	// SHA1 指纹，certutil 使用此格式
	thumbprint := fmt.Sprintf("%X", sha1.Sum(cert.Raw))
	return thumbprint, nil
}

// hideWindow 返回隐藏命令行窗口的 SysProcAttr
func hideWindow() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		HideWindow: true,
	}
}

// isCACertInstalled 检查 CA 证书是否已安装到 Windows 系统根证书存储。
// 默认不带 -user，表示 LocalMachine\Root。
func isCACertInstalled(certPEM []byte) (bool, error) {
	thumbprint, err := getCertThumbprint(certPEM)
	if err != nil {
		return false, fmt.Errorf("获取证书指纹失败: %w", err)
	}
	return isCACertThumbprintInstalled(thumbprint)
}

func isCACertThumbprintInstalled(thumbprint string) (bool, error) {
	output, err := runCommand(context.Background(), windowsCertutilExe, "-verifystore", windowsRootStoreName, thumbprint)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			// certutil 在找不到证书时返回非零退出码。
			logger.Infof("isCACertInstalled: cert not found in system store, thumbprint=%s exitCode=%d", thumbprint, exitErr.ExitCode())
			return false, nil
		}
		return false, fmt.Errorf("执行 certutil 检查系统证书存储失败: %w", err)
	}

	outStr := strings.ToUpper(string(output))
	if strings.Contains(outStr, thumbprint) {
		logger.Infof("isCACertInstalled: cert found in system store, thumbprint=%s", thumbprint)
		return true, nil
	}

	// 某些 Windows 语言环境下 certutil 的文本不同，这里仍然按未找到处理。
	logger.Infof("isCACertInstalled: cert not found in certutil output, thumbprint=%s", thumbprint)
	return false, nil
}

// EnsureLegacySharedCACertRemoved removes the compromised CA shipped by older versions.
func EnsureLegacySharedCACertRemoved() error {
	for _, thumbprint := range legacySharedCASHA1s {
		installed, err := isCACertThumbprintInstalled(thumbprint)
		if err != nil {
			return fmt.Errorf("检查旧版共享 CA 失败: %w", err)
		}
		if !installed {
			continue
		}
		if err := runElevatedCertutilCtx(context.Background(), "-delstore", windowsRootStoreName, thumbprint); err != nil {
			return fmt.Errorf("从 Windows 系统信任存储删除旧版共享 CA %s 失败: %w", thumbprint, err)
		}
		installed, err = isCACertThumbprintInstalled(thumbprint)
		if err != nil {
			return fmt.Errorf("验证旧版共享 CA 删除状态失败: %w", err)
		}
		if installed {
			return fmt.Errorf("删除命令已执行，但 Windows 系统信任存储中仍存在旧版共享 CA %s", thumbprint)
		}
		logger.Infof("ensureLegacySharedCACertRemoved: legacy shared CA %s removed from Windows system store", thumbprint)
	}
	return nil
}

func quotePowerShellLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// runElevatedCertutilCtx 以管理员权限执行 certutil（触发 UAC）。
//
// try/catch + exit $p.ExitCode 是必需的：PowerShell 的 Start-Process -Verb RunAs
// 在用户点击 UAC「取消」时会抛终止性错误，不显式捕获的话这个错误码传不出
// PowerShell 进程本身，1223 就丢了，ErrTrustAuthorizationDeclined 永远走不到。
func runElevatedCertutilCtx(ctx context.Context, args ...string) error {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, quotePowerShellLiteral(arg))
	}
	script := "try { $p = Start-Process -FilePath '" + windowsCertutilExe +
		"' -ArgumentList " + strings.Join(quoted, ",") +
		" -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ErrorAction Stop; exit $p.ExitCode } catch { exit 1223 }"
	out, err := runCommand(ctx, windowsPowerShellExe,
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	if err == nil {
		return nil
	}
	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) && exitErr.ExitCode() == windowsUserCancelCode {
		return ErrTrustAuthorizationDeclined
	}
	return fmt.Errorf("提权执行 certutil 失败: %w: %s", err, strings.TrimSpace(string(out)))
}

// installCACertToWindowsStore 将 CA 证书安装到 Windows 系统根证书存储。
// LocalMachine\Root 需要管理员权限，因此这里会触发 UAC 提权。
func installCACertToWindowsStore(certPEM []byte, certPath string) error {
	thumbprint, err := getCertThumbprint(certPEM)
	if err != nil {
		return fmt.Errorf("获取证书指纹失败: %w", err)
	}

	logger.Infof("installCACertToWindowsStore: installing cert into system store, path=%s thumbprint=%s", certPath, thumbprint)

	if err := runElevatedCertutilCtx(context.Background(), "-addstore", windowsRootStoreName, certPath); err != nil {
		return err
	}

	installed, err := isCACertInstalled(certPEM)
	if err != nil {
		return fmt.Errorf("验证系统证书安装状态失败: %w", err)
	}
	if !installed {
		return fmt.Errorf("证书导入命令已执行，但系统信任存储中未找到证书")
	}

	logger.Infof("installCACertToWindowsStore: cert installed successfully into system store, thumbprint=%s", thumbprint)
	return nil
}

// EnsureCACertInstalled 确保证书已安装到 Windows 系统信任存储。
func EnsureCACertInstalled(certPEM []byte, certPath string) error {
	installed, err := isCACertInstalled(certPEM)
	if err != nil {
		return fmt.Errorf("检查系统证书安装状态失败: %w", err)
	}

	if installed {
		logger.Infof("ensureCACertInstalled: cert already installed in system store, skipping")
		return nil
	}

	logger.Infof("ensureCACertInstalled: cert not installed in system store, installing...")
	return installCACertToWindowsStore(certPEM, certPath)
}

// PlatformSupportsCAInstall 报告当前平台能否自动安装 CA。
func PlatformSupportsCAInstall() bool { return true }

// ListOurCACerts 枚举 Root 存储并按 Subject CN 过滤出我们的 CA。
//
// 不能用 certutil -verifystore <thumbprint>：它只回答「这个指纹在不在」，
// 给不出 CN 维度，因而检不出 CA 轮换留下的同名孤儿。
func ListOurCACerts(ctx context.Context) ([]InstalledCACert, error) {
	out, err := runCommand(ctx, windowsCertutilExe, "-store", windowsRootStoreName)
	if err != nil {
		// 与 macOS 不同：这里枚举的是整个 Root 存储（永远非空，至少有微软自带根），
		// 过滤在 Go 侧按 Subject 做。所以 certutil 的任何非零退出都是真实故障，
		// 没有「空集」这一支——一律冒泡，让上层的 ProbeFailed 生效。
		return nil, fmt.Errorf("枚举 Windows 系统信任存储失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return parseCertutilStore(string(out)), nil
}

func parseCertutilStore(output string) []InstalledCACert {
	var found []InstalledCACert
	var isOurs bool
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "================"):
			isOurs = false
		case strings.HasPrefix(line, "Subject:"):
			isOurs = strings.Contains(line, certs.CASubjectCommonName)
		case isOurs && strings.HasPrefix(line, "Cert Hash(sha1):"):
			fp := strings.ToUpper(strings.ReplaceAll(
				strings.TrimSpace(strings.TrimPrefix(line, "Cert Hash(sha1):")), " ", ""))
			found = append(found, InstalledCACert{FingerprintSHA1: fp, Keychain: windowsRootStoreName})
			isOurs = false
		}
	}
	return found
}

// RemoveCACertByFingerprint 从 Root 存储删除指定指纹的证书（需 UAC 提权）。
func RemoveCACertByFingerprint(ctx context.Context, sha1Fingerprint string) error {
	return runElevatedCertutilCtx(ctx, "-delstore", windowsRootStoreName, sha1Fingerprint)
}

// InstallCACert 无条件执行 -addstore（需 UAC 提权），不因已存在而短路。
func InstallCACert(ctx context.Context, _ []byte, certPath string) error {
	return runElevatedCertutilCtx(ctx, "-addstore", windowsRootStoreName, certPath)
}
