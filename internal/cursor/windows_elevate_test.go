//go:build windows

package cursor

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
)

// encodedCommandPattern 抓出外层脚本里 -EncodedCommand 的那段 base64。
var encodedCommandPattern = regexp.MustCompile(`'-EncodedCommand','([A-Za-z0-9+/=]+)'`)

// decodeInnerScript 还原提权进程里真正执行的脚本。
func decodeInnerScript(t *testing.T, outer string) string {
	t.Helper()
	match := encodedCommandPattern.FindStringSubmatch(outer)
	if match == nil {
		t.Fatalf("外层脚本里找不到 -EncodedCommand: %s", outer)
	}
	raw, err := base64.StdEncoding.DecodeString(match[1])
	if err != nil {
		t.Fatalf("base64 解码失败: %v", err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("UTF-16LE 字节数必须成对，实际 %d", len(raw))
	}
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i < len(raw); i += 2 {
		units = append(units, uint16(raw[i])|uint16(raw[i+1])<<8)
	}
	return string(utf16.Decode(units))
}

// I3 的核心回归：一次重装只能弹一次 UAC。
// 逐个调用是 N+1 次授权，用户在第 N 次点取消时信任库已被削掉一半、新证书没装上。
func TestApplyTrustChangesUsesSingleElevation(t *testing.T) {
	var invocations int
	var outer string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		invocations++
		outer = args[len(args)-1]
		return nil, nil
	})

	err := ApplyTrustChanges(context.Background(), TrustChangeSet{
		RemoveFingerprints: []string{"AAAA1111", "BBBB2222"},
		InstallCertPath:    `C:\Users\me\ca.crt`,
	})
	if err != nil {
		t.Fatalf("ApplyTrustChanges: %v", err)
	}
	if invocations != 1 {
		t.Fatalf("批量变更必须只起一个进程，实际 %d 次", invocations)
	}
	if got := strings.Count(outer, "RunAs"); got != 1 {
		t.Fatalf("必须只提权一次，实际 %d 次 RunAs: %s", got, outer)
	}

	inner := decodeInnerScript(t, outer)
	for _, want := range []string{"'-delstore' 'Root' 'AAAA1111'", "'-delstore' 'Root' 'BBBB2222'",
		`'-addstore' 'Root' 'C:\Users\me\ca.crt'`} {
		if !strings.Contains(inner, want) {
			t.Fatalf("提权脚本缺少 %q:\n%s", want, inner)
		}
	}
}

// I6：纯移除（没有安装目标）同样必须只弹一次 UAC——RemoveCursorCATrust 不再
// 逐个调用 RemoveCACertByFingerprint，N 张残留证书要合并进同一次提权。
func TestApplyTrustChangesRemoveOnlyUsesSingleElevation(t *testing.T) {
	var invocations int
	var outer string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		invocations++
		outer = args[len(args)-1]
		return nil, nil
	})

	err := ApplyTrustChanges(context.Background(), TrustChangeSet{
		RemoveFingerprints: []string{"AAAA1111", "BBBB2222"},
	})
	if err != nil {
		t.Fatalf("ApplyTrustChanges: %v", err)
	}
	if invocations != 1 {
		t.Fatalf("纯移除也必须只起一个进程，实际 %d 次", invocations)
	}
	if got := strings.Count(outer, "RunAs"); got != 1 {
		t.Fatalf("必须只提权一次，实际 %d 次 RunAs: %s", got, outer)
	}

	inner := decodeInnerScript(t, outer)
	for _, want := range []string{"'-delstore' 'Root' 'AAAA1111'", "'-delstore' 'Root' 'BBBB2222'"} {
		if !strings.Contains(inner, want) {
			t.Fatalf("提权脚本缺少 %q:\n%s", want, inner)
		}
	}
}

// 清理失败必须显式聚合：$LASTEXITCODE 只反映最后一条命令，
// 不记住第一个失败的话，后一条 delstore 成功就把前面的失败盖掉了。
func TestTrustChangeScriptKeepsFirstCleanupFailure(t *testing.T) {
	script := buildTrustChangeScript(TrustChangeSet{
		RemoveFingerprints: []string{"AAAA1111", "BBBB2222"},
		InstallCertPath:    `C:\ca.crt`,
	})
	guard := "if ($LASTEXITCODE -ne 0 -and $cleanup -eq 0) { $cleanup = $LASTEXITCODE }"
	if got := strings.Count(script, guard); got != 2 {
		t.Fatalf("每条清理后都要聚合退出码，实际 %d 处:\n%s", got, script)
	}
	// 安装失败的退出码优先，清理失败降级成哨兵码 —— 两类失败的严重性不同。
	if !strings.Contains(script, "if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }") {
		t.Fatalf("安装失败必须原样带出退出码:\n%s", script)
	}
	if !strings.Contains(script, "if ($cleanup -ne 0) { exit "+strconv.Itoa(windowsCleanupFailedCode)+" }") {
		t.Fatalf("清理失败必须以哨兵码反映出来，否则安装成功就把它盖掉了:\n%s", script)
	}
	if strings.Index(script, "-addstore") < strings.LastIndex(script, "-delstore") {
		t.Fatalf("安装必须在全部清理之后，否则刚装好的证书会被随后的清理误删:\n%s", script)
	}
}

// 安装成功、清理失败：不能算整体失败，否则一张删不掉的旧证书会连带跳过
// 安装后的代理设置写入，退回「界面说已接管、实际没接管」。
func TestApplyTrustChangesTreatsCleanupFailureAsResidueNotFailure(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, &fakeExitError{code: windowsCleanupFailedCode}
	})
	err := ApplyTrustChanges(context.Background(), TrustChangeSet{
		RemoveFingerprints: []string{"AAAA1111"},
		InstallCertPath:    `C:\ca.crt`,
	})
	if err != nil {
		t.Fatalf("安装成功时清理失败不应算整体失败: %v", err)
	}
}

// 只清理不安装时，清理失败就是真失败 —— 没有「装好了」可以兜底。
func TestApplyTrustChangesFailsWhenCleanupOnlyChangeFails(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("CertUtil: -delstore command FAILED"), &fakeExitError{code: 1}
	})
	err := ApplyTrustChanges(context.Background(), TrustChangeSet{RemoveFingerprints: []string{"AAAA1111"}})
	if err == nil {
		t.Fatal("纯清理变更集的失败必须冒泡")
	}
}

// 安装本身失败仍必须冒泡：哨兵码只覆盖「装好了但没清干净」这一种。
func TestApplyTrustChangesPropagatesInstallFailure(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("CertUtil: -addstore command FAILED: 0x80070005"), &fakeExitError{code: 5}
	})
	err := ApplyTrustChanges(context.Background(), TrustChangeSet{
		RemoveFingerprints: []string{"AAAA1111"},
		InstallCertPath:    `C:\ca.crt`,
	})
	if err == nil || !strings.Contains(err.Error(), "0x80070005") {
		t.Fatalf("安装失败必须带原始输出冒泡: %v", err)
	}
}

// 只清理不安装时退出码取聚合到的清理失败，不能恒 0。
func TestTrustChangeScriptExitsWithCleanupWhenNoInstall(t *testing.T) {
	script := buildTrustChangeScript(TrustChangeSet{RemoveFingerprints: []string{"AAAA1111"}})
	if strings.Contains(script, "-addstore") {
		t.Fatalf("没有安装目标时不应出现 addstore:\n%s", script)
	}
	if !strings.Contains(script, "exit $cleanup\n") {
		t.Fatalf("只清理时必须以聚合退出码收尾:\n%s", script)
	}
}

// D1：certutil 起不来（二进制缺失/被 AppLocker 拦截）必须落进 catch 显式失败，
// 不能让异常悄悄溜过、继续跑到后面把 $null 当成功退出。
// 这条只能断言生成的脚本文本——运行期行为需要真实 Windows 才能验证，
// 已加进 fix-B-report.md 的「需要在 Windows 机器上确认的清单」。
func TestTrustChangeScriptWrapsWithErrorHandling(t *testing.T) {
	for _, change := range []TrustChangeSet{
		{RemoveFingerprints: []string{"AAAA1111"}},
		{RemoveFingerprints: []string{"AAAA1111"}, InstallCertPath: `C:\ca.crt`},
		{InstallCertPath: `C:\ca.crt`},
	} {
		script := buildTrustChangeScript(change)
		if !strings.HasPrefix(script, "$ErrorActionPreference = 'Stop'\ntry {\n") {
			t.Fatalf("内层脚本必须以 $ErrorActionPreference = 'Stop' + try 开头:\n%s", script)
		}
		if !strings.Contains(script, "} catch {\n  [Console]::Error.WriteLine($_.Exception.Message)\n  exit 1\n}\n") {
			t.Fatalf("内层脚本必须有 catch 分支，把起不来的 certutil 显式报成失败:\n%s", script)
		}
		// exit $null 的形态必须被堵死：每条 certutil 调用后都要收敛 $LASTEXITCODE。
		delstoreCalls := strings.Count(script, "-delstore")
		addstoreCalls := strings.Count(script, "-addstore")
		normalizeCalls := strings.Count(script, windowsNormalizeLastExitCode)
		if normalizeCalls != delstoreCalls+addstoreCalls {
			t.Fatalf("每条 certutil 调用后都要收敛 $LASTEXITCODE，实际 %d 条调用只有 %d 处收敛:\n%s",
				delstoreCalls+addstoreCalls, normalizeCalls, script)
		}
	}
}

// 空变更集不该弹 UAC —— 无事可做还要用户授权是纯粹的骚扰。
func TestApplyTrustChangesSkipsElevationOnEmptyChange(t *testing.T) {
	var invocations int
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		invocations++
		return nil, nil
	})
	if err := ApplyTrustChanges(context.Background(), TrustChangeSet{}); err != nil {
		t.Fatalf("空变更集应是 no-op: %v", err)
	}
	if invocations != 0 {
		t.Fatalf("空变更集不得提权，实际 %d 次", invocations)
	}
}

// 批量路径与单条路径共用同一个 wrapper，取消语义必须一致。
func TestApplyTrustChangesReportsUserCancel(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, &fakeExitError{code: windowsUserCancelCode}
	})
	err := ApplyTrustChanges(context.Background(), TrustChangeSet{InstallCertPath: `C:\ca.crt`})
	if !errors.Is(err, ErrTrustAuthorizationDeclined) {
		t.Fatalf("want ErrTrustAuthorizationDeclined, got %v", err)
	}
}

// -EncodedCommand 的载荷必须是 UTF-16LE：编错了提权进程会执行乱码或直接失败，
// 而外层进程仍以 0 退出，表现为「点了安装什么也没发生」。
func TestEncodedCommandRoundTripsUTF16(t *testing.T) {
	var outer string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		outer = args[len(args)-1]
		return nil, nil
	})
	if err := runElevatedPowerShell(context.Background(), "exit 42\n"); err != nil {
		t.Fatalf("runElevatedPowerShell: %v", err)
	}
	if got := decodeInnerScript(t, outer); got != "exit 42\n" {
		t.Fatalf("内层脚本还原错误: %q", got)
	}
}

// 路径里的单引号必须按 PowerShell 字面量规则加倍，否则脚本被截断或注入。
func TestCertutilCallQuotesArguments(t *testing.T) {
	got := certutilCall("-addstore", "Root", `C:\it's here\ca.crt`)
	want := `& 'certutil.exe' '-addstore' 'Root' 'C:\it''s here\ca.crt'`
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
