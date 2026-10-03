package cursor

import (
	"context"
	"os/exec"
)

// commandRunner 是 internal/cursor 调用外部系统命令的唯一出口。
//
// 存在的理由是可测性：security / certutil 这类命令会真的改动开发机的钥匙串
// 并弹出授权框。把 HOME 指向临时目录只能让「查不到」，不能让「不写」——
// 没有这层 seam，第一个给证书路径写测试的人会让 go test ./... 卡在授权框上。
type commandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

var runCommand commandRunner = defaultRunCommand

func defaultRunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	if err := refuseSystemCommand(name); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	applyHideWindow(cmd)
	return cmd.CombinedOutput()
}
