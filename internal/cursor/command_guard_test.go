package cursor

import (
	"context"
	"errors"
	"testing"
)

// allowSystemCommands 供真机探针在单个测试内放行系统命令,结束后自动恢复拒绝。
func allowSystemCommands(t *testing.T) {
	t.Helper()
	probeSystemCommandsAllowed.Store(true)
	t.Cleanup(func() { probeSystemCommandsAllowed.Store(false) })
}

// app / bridge 等测试二进制同样链接本包,却没有 runCommand 替身:真实实现必须在测试进程里
// 拒绝会改动钥匙串、launchd 环境、证书库、计划任务的命令。参数故意非法,守卫失效也只会得到用法错误。
func TestDefaultRunCommandRefusesSystemCommandsUnderTest(t *testing.T) {
	names := []string{"launchctl", "/usr/bin/security", "SECURITY", "certutil.exe", "powershell.exe", "schtasks"}
	for _, name := range names {
		_, err := defaultRunCommand(context.Background(), name, "vibeone-guard-probe-invalid-subcommand")
		if !errors.Is(err, errSystemCommandRefused) {
			t.Errorf("%s 未被拒绝: err=%v", name, err)
		}
	}
}

func TestDefaultRunCommandStillRunsOrdinaryCommands(t *testing.T) {
	_, err := defaultRunCommand(context.Background(), "vibeone-no-such-binary-xyz")
	if err == nil || errors.Is(err, errSystemCommandRefused) {
		t.Fatalf("普通命令应照常执行(此处因不存在而失败), err=%v", err)
	}
}

func TestAllowSystemCommandsIsScopedToTest(t *testing.T) {
	t.Run("probe", func(t *testing.T) {
		allowSystemCommands(t)
		if err := refuseSystemCommand("security"); err != nil {
			t.Fatalf("探针放行后不应拒绝: %v", err)
		}
	})
	if err := refuseSystemCommand("security"); !errors.Is(err, errSystemCommandRefused) {
		t.Fatalf("探针结束后必须恢复拒绝, err=%v", err)
	}
}
