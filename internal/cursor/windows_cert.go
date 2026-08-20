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
	"strconv"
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
	// windowsRootStorePath 是 PowerShell 证书提供程序里的机器根存储。
	// 读它不需要提权 —— 探测路径绝不能弹 UAC。
	windowsRootStorePath = `Cert:\LocalMachine\Root`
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

func isCACertThumbprintInstalled(ctx context.Context, thumbprint string) (bool, error) {
	output, err := runCommand(ctx, windowsCertutilExe, "-verifystore", windowsRootStoreName, thumbprint)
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
	ctx := context.Background()
	for _, thumbprint := range legacySharedCASHA1s {
		installed, err := isCACertThumbprintInstalled(ctx, thumbprint)
		if err != nil {
			return fmt.Errorf("检查旧版共享 CA 失败: %w", err)
		}
		if !installed {
			continue
		}
		if err := runElevatedCertutilCtx(ctx, "-delstore", windowsRootStoreName, thumbprint); err != nil {
			return fmt.Errorf("从 Windows 系统信任存储删除旧版共享 CA %s 失败: %w", thumbprint, err)
		}
		installed, err = isCACertThumbprintInstalled(ctx, thumbprint)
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

// InstalledLegacySharedCAs 返回仍在信任库里的、私钥已泄露的旧共享 CA 指纹。
//
// 这里不能按 CN 过滤：legacy 表里的 whistle CA 与我们不同名，一过滤就漏。
// 所以枚举整个 Root 存储再在 Go 侧按指纹取交集。
func InstalledLegacySharedCAs(ctx context.Context) []string {
	installed, err := listRootStoreThumbprints(ctx, "")
	if err != nil {
		// 保持既有签名（无 error 返回）：枚举失败时按「没有 legacy 残留」处理，
		// 真正的探测失败由同一轮的 ListOurCACerts 冒泡成 ProbeFailed。
		logger.Infof("InstalledLegacySharedCAs: 枚举 Root 存储失败，按无残留处理 err=%v", err)
		return nil
	}
	present := make(map[string]struct{}, len(installed))
	for _, thumbprint := range installed {
		present[thumbprint] = struct{}{}
	}
	var found []string
	for _, thumbprint := range legacySharedCASHA1s {
		if _, ok := present[thumbprint]; ok {
			found = append(found, thumbprint)
		}
	}
	return found
}

func quotePowerShellLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// powerShellWildcardEscaper 转义 -like 模式里的通配元字符。
// 反引号必须一并进表：漏掉它，CN 里的反引号会被 -like 当成转义符吃掉后一个字符。
var powerShellWildcardEscaper = strings.NewReplacer("`", "``", "*", "`*", "?", "`?", "[", "`[", "]", "`]")

// powerShellContainsPattern 把字面量包成 -like 的「包含」模式。
//
// 单引号字符串不解释反引号，转义符会原样进入模式后再由 -like 解释 —— 这正是要的。
func powerShellContainsPattern(value string) string {
	return quotePowerShellLiteral("*" + powerShellWildcardEscaper.Replace(value) + "*")
}

// listRootStoreThumbprints 枚举 Root 存储里的 SHA-1 指纹（大写、无分隔符）。
//
// 不解析 certutil 的文本：它的标签（"Subject:" / "Cert Hash(sha1):"）随 Windows
// 显示语言变化，中文/日文系统上认死英文字面量必然匹配不到 → 结果空且 err 为 nil
// → 卡片说「未安装」→ 用户点安装 → UAC → certutil 装成功 → 再探测仍为空，
// 构成 spec §4.2 要消灭的 UAC 死循环。Thumbprint 是纯 hex，不受 locale 影响。
//
// subjectPattern 为空表示不加过滤，枚举整个存储。
func listRootStoreThumbprints(ctx context.Context, subjectPattern string) ([]string, error) {
	pipeline := "Get-ChildItem -Path " + quotePowerShellLiteral(windowsRootStorePath)
	if subjectPattern != "" {
		pipeline += " | Where-Object { $_.Subject -like " + subjectPattern + " }"
	}
	// $ErrorActionPreference + 显式 exit 1：-Command 模式下非终止性错误不改退出码，
	// 不强制成终止性错误，「读不到存储」就会伪装成合法空集，ProbeFailed 永远走不到。
	script := "$ErrorActionPreference = 'Stop'; try { " + pipeline +
		" | ForEach-Object { $_.Thumbprint } } catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }"
	out, err := runCommand(ctx, windowsPowerShellExe,
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	if err != nil {
		return nil, fmt.Errorf("枚举 Windows 系统信任存储失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return parseThumbprintLines(string(out)), nil
}

// parseThumbprintLines 逐行归一化指纹；空输出是合法空集，返回 nil。
//
// Thumbprint 本就是大写无分隔符，与 InstalledCACert.FingerprintSHA1 口径一致；
// ToUpper 与去空格只是防御，不依赖它们成立。
func parseThumbprintLines(output string) []string {
	var found []string
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		thumbprint := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(scanner.Text()), " ", ""))
		if thumbprint != "" {
			found = append(found, thumbprint)
		}
	}
	return found
}

// powerShellElevationCatch 是提权 wrapper 的 catch 分支。
//
// -ErrorAction Stop 会把「certutil.exe 不存在」「组策略禁止 RunAs」「Start-Process
// 自身失败」全部推进 catch。旧实现无条件 exit 1223，于是这些真实故障被映射成
// ErrTrustAuthorizationDeclined，UI 说「用户取消了系统授权」——故障被伪装成用户
// 行为，用户与我们都无从排查。只有真的取消才配拿 1223，其余带着原始输出冒泡。
//
// 沿 InnerException 链找 NativeErrorCode：取消时 PowerShell 有时直接抛
// Win32Exception，有时把它包进 InvalidOperationException，只查一层会漏判其中一种。
func powerShellElevationCatch() string {
	code := strconv.Itoa(windowsUserCancelCode)
	return "catch { $e = $_.Exception; while ($e) { if ($e.NativeErrorCode -eq " + code +
		") { exit " + code + " }; $e = $e.InnerException }; " +
		"[Console]::Error.WriteLine($_.Exception.Message); exit 1 }"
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
		" -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ErrorAction Stop; exit $p.ExitCode } " +
		powerShellElevationCatch()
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

// PlatformSupportsCAInstall 报告当前平台能否自动安装 CA。
func PlatformSupportsCAInstall() bool { return true }

// ListOurCACerts 枚举 Root 存储并按 Subject CN 过滤出我们的 CA。
//
// 不能用 certutil -verifystore <thumbprint>：它只回答「这个指纹在不在」，
// 给不出 CN 维度，因而检不出 CA 轮换留下的同名孤儿。
func ListOurCACerts(ctx context.Context) ([]InstalledCACert, error) {
	thumbprints, err := listRootStoreThumbprints(ctx, powerShellContainsPattern(certs.CASubjectCommonName))
	if err != nil {
		// 枚举失败一律冒泡，没有「空集」这一支：把它当成空集会让上层判成
		// Trusted=false 并静默关闭 Cursor 接管，而 ProbeFailed 分支正为此设计。
		return nil, err
	}
	var found []InstalledCACert
	for _, thumbprint := range thumbprints {
		found = append(found, InstalledCACert{FingerprintSHA1: thumbprint, Keychain: windowsRootStoreName})
	}
	return found, nil
}

// RemoveCACertByFingerprint 从 Root 存储删除指定指纹的证书（需 UAC 提权）。
func RemoveCACertByFingerprint(ctx context.Context, sha1Fingerprint string) error {
	return runElevatedCertutilCtx(ctx, "-delstore", windowsRootStoreName, sha1Fingerprint)
}

// InstallCACert 无条件执行 -addstore（需 UAC 提权），不因已存在而短路。
func InstallCACert(ctx context.Context, _ []byte, certPath string) error {
	return runElevatedCertutilCtx(ctx, "-addstore", windowsRootStoreName, certPath)
}
