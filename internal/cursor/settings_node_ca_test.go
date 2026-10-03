package cursor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

type recordedCommand struct {
	name string
	args []string
}

// recordCommands 用假 runCommand 记录每次外部命令调用,并返回预设输出。
func recordCommands(t *testing.T, out []byte, err error) *[]recordedCommand {
	t.Helper()
	calls := &[]recordedCommand{}
	swapCommandRunner(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, recordedCommand{name: name, args: slices.Clone(args)})
		return out, err
	})
	return calls
}

func requireDarwinLaunchctl(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("launchctl 只在 macOS 分支调用")
	}
	// t.Setenv 负责在结束时还原进程环境变量。
	t.Setenv("NODE_EXTRA_CA_CERTS", "")
}

func assertSingleCommand(t *testing.T, calls []recordedCommand, name string, args ...string) {
	t.Helper()
	if len(calls) != 1 || calls[0].name != name || !slices.Equal(calls[0].args, args) {
		t.Fatalf("外部命令 = %+v, want 恰好一次 %s %v", calls, name, args)
	}
}

func TestSetSystemNodeExtraCACertsPassesExactLaunchctlArgs(t *testing.T) {
	requireDarwinLaunchctl(t)
	calls := recordCommands(t, nil, nil)
	path := filepath.Join(t.TempDir(), "ca.crt")

	if err := SetSystemNodeExtraCACerts("  " + path + "\n"); err != nil {
		t.Fatalf("SetSystemNodeExtraCACerts: %v", err)
	}
	assertSingleCommand(t, *calls, "launchctl", "setenv", "NODE_EXTRA_CA_CERTS", path)
	if got := os.Getenv("NODE_EXTRA_CA_CERTS"); got != path {
		t.Fatalf("进程环境变量 = %q, want %q", got, path)
	}
}

func TestClearSystemNodeExtraCACertsPassesExactLaunchctlArgs(t *testing.T) {
	requireDarwinLaunchctl(t)
	calls := recordCommands(t, nil, nil)

	if err := ClearSystemNodeExtraCACerts(); err != nil {
		t.Fatalf("ClearSystemNodeExtraCACerts: %v", err)
	}
	assertSingleCommand(t, *calls, "launchctl", "unsetenv", "NODE_EXTRA_CA_CERTS")
	if _, ok := os.LookupEnv("NODE_EXTRA_CA_CERTS"); ok {
		t.Fatal("进程环境变量应已清除")
	}
}

func TestNodeExtraCACertsLaunchctlFailureKeepsMessage(t *testing.T) {
	requireDarwinLaunchctl(t)
	recordCommands(t, []byte("  denied\n"), errors.New("exit status 1"))

	if err := SetSystemNodeExtraCACerts("/tmp/ca.crt"); err == nil ||
		err.Error() != "写入 macOS 用户环境变量失败: exit status 1: denied" {
		t.Fatalf("setenv 失败文案 = %v", err)
	}
	if err := ClearSystemNodeExtraCACerts(); err == nil ||
		err.Error() != "清理 macOS 用户环境变量失败: exit status 1: denied" {
		t.Fatalf("unsetenv 失败文案 = %v", err)
	}
}
