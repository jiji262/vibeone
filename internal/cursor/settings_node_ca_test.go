package cursor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"cursor/internal/appdata"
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

	if _, err := SetSystemNodeExtraCACerts("  " + path + "\n"); err != nil {
		t.Fatalf("SetSystemNodeExtraCACerts: %v", err)
	}
	assertNodeCommand(t, *calls, "setenv", "NODE_EXTRA_CA_CERTS", path)
	if got := os.Getenv("NODE_EXTRA_CA_CERTS"); got != path {
		t.Fatalf("进程环境变量 = %q, want %q", got, path)
	}
}

func TestClearSystemNodeExtraCACertsPassesExactLaunchctlArgs(t *testing.T) {
	requireDarwinLaunchctl(t)
	owned := appdata.CACertFilePath()
	t.Setenv("NODE_EXTRA_CA_CERTS", owned)
	calls := recordCommands(t, []byte(owned+"\n"), nil)

	if err := ClearSystemNodeExtraCACerts(); err != nil {
		t.Fatalf("ClearSystemNodeExtraCACerts: %v", err)
	}
	assertNodeCommand(t, *calls, "unsetenv", "NODE_EXTRA_CA_CERTS")
	if _, ok := os.LookupEnv("NODE_EXTRA_CA_CERTS"); ok {
		t.Fatal("进程环境变量应已清除")
	}
}

func TestNodeExtraCACertsLaunchctlFailureKeepsMessage(t *testing.T) {
	requireDarwinLaunchctl(t)
	var current string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "getenv" {
			return []byte(current), nil
		}
		return []byte("  denied\n"), errors.New("exit status 1")
	})

	if _, err := SetSystemNodeExtraCACerts("/tmp/ca.crt"); err == nil ||
		err.Error() != "写入 macOS 用户环境变量失败: exit status 1: denied" {
		t.Fatalf("setenv 失败文案 = %v", err)
	}
	if os.Getenv(nodeCAEnv) != "" {
		t.Fatal("登录会话写入失败时不应修改进程变量")
	}
	current = appdata.CACertFilePath()
	if err := ClearSystemNodeExtraCACerts(); err == nil ||
		err.Error() != "清理 macOS 用户环境变量失败: exit status 1: denied" {
		t.Fatalf("unsetenv 失败文案 = %v", err)
	}
}

func assertNodeCommand(t *testing.T, calls []recordedCommand, args ...string) {
	t.Helper()
	if len(calls) != 2 {
		t.Fatalf("应先检查再变更，实际命令 %+v", calls)
	}
	assertSingleCommand(t, calls[:1], "launchctl", "getenv", "NODE_EXTRA_CA_CERTS")
	assertSingleCommand(t, calls[1:], "launchctl", args...)
}

func TestUndoNodeCAOnlyRevertsNewSessionValue(t *testing.T) {
	requireDarwinLaunchctl(t)
	owned := appdata.CACertFilePath()
	for _, previous := range []string{"", owned} {
		t.Run(filepath.Base(previous), func(t *testing.T) {
			t.Setenv(nodeCAEnv, previous)
			current := previous
			writes := 0
			swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
				switch args[0] {
				case "getenv":
					return []byte(current), nil
				case "setenv":
					current = args[2]
				case "unsetenv":
					current = ""
				}
				writes++
				return nil, nil
			})
			undo, err := SetSystemNodeExtraCACerts(owned)
			if err != nil || current != owned || os.Getenv(nodeCAEnv) != owned {
				t.Fatalf("准备失败: %v", err)
			}
			if err := undo(); err != nil || current != previous || os.Getenv(nodeCAEnv) != previous {
				t.Fatalf("撤回没有恢复原值: %v", err)
			}
			if previous == owned && writes != 0 {
				t.Fatal("已经设置的证书路径不应改写")
			}
		})
	}
}
