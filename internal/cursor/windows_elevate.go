//go:build windows

package cursor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"cursor/internal/logger"
)

// certutilCall 拼一条 certutil 调用。用调用运算符 & 而不是拼命令行，
// 每个参数各自成为单引号字面量，路径里的空格与引号不会改变分词。
func certutilCall(args ...string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, quotePowerShellLiteral(arg))
	}
	return "& " + quotePowerShellLiteral(windowsCertutilExe) + " " + strings.Join(quoted, " ")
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

// utf16LEBytes 按 -EncodedCommand 要求的 UTF-16LE（无 BOM）编码脚本。
func utf16LEBytes(script string) []byte {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, 0, len(units)*2)
	for _, unit := range units {
		buf = append(buf, byte(unit), byte(unit>>8))
	}
	return buf
}

// runElevatedPowerShell 用一次 UAC 授权执行一整段 PowerShell。
//
// 被提权的是 powershell.exe 而不是 certutil.exe：批量变更必须在同一个提权进程里
// 跑完，否则每条 certutil 各弹一次授权框。
//
// inner 走 -EncodedCommand 传递：base64(UTF-16LE) 只含 [A-Za-z0-9+/=]，塞进外层
// 单引号字面量零转义，避开「脚本里再套脚本」的多层引号地雷。也不落临时 .ps1——
// 提权执行一个用户可写目录里的脚本文件是本地提权的 TOCTOU 口子。
func runElevatedPowerShell(ctx context.Context, inner string) error {
	argList := []string{
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(utf16LEBytes(inner)),
	}
	quoted := make([]string, 0, len(argList))
	for _, arg := range argList {
		quoted = append(quoted, quotePowerShellLiteral(arg))
	}
	script := "try { $p = Start-Process -FilePath " + quotePowerShellLiteral(windowsPowerShellExe) +
		" -ArgumentList " + strings.Join(quoted, ",") +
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

// windowsCleanupFailedCode 是「安装成功、但残留清理里有失败」的哨兵退出码。
//
// 必须走退出码而不是 stderr：提权子进程的输出**拿不到**——Start-Process 的 -Verb
// 与 -RedirectStandard* 互斥（前者要求 UseShellExecute），子进程带着自己的隐藏
// 控制台，父进程一个字节也读不到。退出码是这条路上唯一的返回通道。
//
// 取 0x43480001（高半字 0x4348 是 CH 两个字母的 ASCII）这种 certutil 产生不出来
// 的值：它的退出码要么是小整数，要么是设了 severity 位的 HRESULT（0x8xxxxxxx），
// 撞不上这里。万一撞了，后果只是把一次安装失败误读成清理失败。
const windowsCleanupFailedCode = 0x43480001

// windowsNormalizeLastExitCode 是「exit $null 伪装成功」的第二道防线。
//
// $ErrorActionPreference = 'Stop' 能让「certutil.exe 起不来」这类异常落进 catch，
// 但不保证 $LASTEXITCODE 在所有分支下都被真实赋值——只要它仍是 $null，后面的
// "-ne 0" 判断就会把 $null 当成"非零"为真，进而 exit $null：退出码 0，
// 与真正成功无法区分。每条 certutil 调用后立即把 $null 收敛成非零，堵死这条路。
const windowsNormalizeLastExitCode = "if ($null -eq $LASTEXITCODE) { $LASTEXITCODE = 1 }"

// buildTrustChangeScript 拼出在提权进程里执行的批量脚本。
//
// $cleanup 显式记住**第一个**清理失败：不这么聚合，后一条 delstore 成功就把前面
// 的失败盖掉了（$LASTEXITCODE 只反映最后一条命令）。收尾时安装的退出码优先，
// 清理失败降级成哨兵码 —— 两类失败的严重性不同，合并成一个码就分不开了。
func buildTrustChangeScript(change TrustChangeSet) string {
	var body strings.Builder
	body.WriteString("$cleanup = 0\n")
	for _, fingerprint := range change.RemoveFingerprints {
		body.WriteString(certutilCall("-delstore", windowsRootStoreName, fingerprint))
		body.WriteString("\n" + windowsNormalizeLastExitCode + "\n")
		body.WriteString("if ($LASTEXITCODE -ne 0 -and $cleanup -eq 0) { $cleanup = $LASTEXITCODE }\n")
	}
	if change.InstallCertPath == "" {
		body.WriteString("exit $cleanup\n")
		return wrapTrustChangeScript(body.String())
	}
	body.WriteString(certutilCall("-addstore", windowsRootStoreName, change.InstallCertPath))
	body.WriteString("\n" + windowsNormalizeLastExitCode + "\n")
	body.WriteString("if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n")
	body.WriteString("if ($cleanup -ne 0) { exit " + strconv.Itoa(windowsCleanupFailedCode) + " }\n")
	body.WriteString("exit 0\n")
	return wrapTrustChangeScript(body.String())
}

// wrapTrustChangeScript 给内层脚本包一层 $ErrorActionPreference = 'Stop' + try/catch，
// 抄的是 listRootStoreThumbprints（windows_cert.go）已经在用的同一条写法。
//
// 没有这一层时，certutil.exe 起不来（二进制缺失，或被 AppLocker / WDAC / EDR
// 拦截）会抛异常但不终止脚本：PowerShell 写一条 error record 后继续往下跑，
// $LASTEXITCODE 从未被赋值，后面的 "-ne 0" 判断把 $null 当成非零，最终
// exit $null 退出码是 0 —— Go 侧把「什么都没装」误判成安装成功。
// 包一层后，这类异常显式落进 catch，以退出码 1 冒泡成真实错误。
func wrapTrustChangeScript(body string) string {
	return "$ErrorActionPreference = 'Stop'\ntry {\n" + body +
		"} catch {\n  [Console]::Error.WriteLine($_.Exception.Message)\n  exit 1\n}\n"
}

// ApplyTrustChanges 用一次 UAC 授权把「清残留 + 装当前证书」一起做完（spec §3.0）。
//
// 安装成功但清理有失败时不算失败：那时的正确表达是「装好了，还有残留」——
// 下一次探测会把残留报成 orphans/legacy，卡片显示 needs_attention，用户可再点一次。
// 若把它算成失败，一张删不掉的旧证书就会连带跳过安装后的代理设置写入，
// 退回到「界面说已接管、实际没接管」的老毛病。
func ApplyTrustChanges(ctx context.Context, change TrustChangeSet) error {
	if len(change.RemoveFingerprints) == 0 && change.InstallCertPath == "" {
		return nil
	}
	logger.Infof("applyTrustChanges: 一次提权处理 removals=%d install=%q",
		len(change.RemoveFingerprints), change.InstallCertPath)
	err := runElevatedPowerShell(ctx, buildTrustChangeScript(change))
	if err == nil || change.InstallCertPath == "" {
		return err
	}
	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) && exitErr.ExitCode() == windowsCleanupFailedCode {
		logger.Errorf("applyTrustChanges: 证书已安装，但残留清理未完成，将显示为残留证书 err=%v", err)
		return nil
	}
	return err
}
