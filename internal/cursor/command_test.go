package cursor

import (
	"context"
	"errors"
	"testing"
)

// swapCommandRunner 在测试期间替换命令执行器，并在测试结束时自动恢复。
func swapCommandRunner(t *testing.T, fake commandRunner) {
	t.Helper()
	original := runCommand
	runCommand = fake
	t.Cleanup(func() { runCommand = original })
}

// 用 sentinel 错误做身份标记：子测试里必须命中 fake，子测试结束后必须恢复成
// 那个不会返回 sentinel 的真实实现。只断言 runCommand != nil 是空转
// （它从来不会是 nil），必须断言行为本身。
func TestSwapCommandRunnerIsScopedToSubtest(t *testing.T) {
	sentinel := errors.New("sentinel")

	t.Run("inner", func(t *testing.T) {
		swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
			return nil, sentinel
		})
		if _, err := runCommand(context.Background(), "x"); !errors.Is(err, sentinel) {
			t.Fatalf("子测试内应命中 fake，实际 %v", err)
		}
	})

	// 子测试结束后 t.Cleanup 已执行。真实实现执行一个不存在的命令会失败，
	// 但绝不会返回 sentinel —— 以此证明 fake 已被摘掉。
	_, err := runCommand(context.Background(), "cursorhub-no-such-binary-xyz")
	if errors.Is(err, sentinel) {
		t.Fatal("子测试结束后 runCommand 仍是 fake —— t.Cleanup 未生效")
	}
}

func TestSwapCommandRunnerFakeSeesArgs(t *testing.T) {
	var gotName string
	var gotArgs []string
	swapCommandRunner(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		gotName, gotArgs = name, args
		return []byte("fake"), nil
	})
	out, err := runCommand(context.Background(), "security", "find-certificate", "-a")
	if err != nil || string(out) != "fake" {
		t.Fatalf("fake runner not in effect: out=%q err=%v", out, err)
	}
	if gotName != "security" || len(gotArgs) != 2 || gotArgs[0] != "find-certificate" {
		t.Fatalf("fake 收到的参数不对: name=%q args=%v", gotName, gotArgs)
	}
}
