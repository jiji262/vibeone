package cursor

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// errSystemCommandRefused 表示测试进程拒绝真正执行会改动本机系统状态的命令。
var errSystemCommandRefused = errors.New("测试进程拒绝执行系统命令")

// guardedSystemCommands 是会改动钥匙串、launchd 环境、证书库或计划任务的命令(小写、去掉 .exe)。
var guardedSystemCommands = map[string]bool{
	"launchctl": true, "security": true, "certutil": true, "powershell": true, "schtasks": true,
}

// probeSystemCommandsAllowed 仅由 env-gated 真机探针在单个测试内置为 true。
var probeSystemCommandsAllowed atomic.Bool

// refuseSystemCommand 在测试进程中拒绝 guardedSystemCommands。
// app / bridge 等测试二进制也链接本包,没有 runCommand 替身时不能真的改动开发机。
func refuseSystemCommand(name string) error {
	if !testing.Testing() || probeSystemCommandsAllowed.Load() {
		return nil
	}
	// macOS 默认文件系统不区分大小写,SECURITY 同样会解析到 /usr/bin/security。
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe")
	if !guardedSystemCommands[base] {
		return nil
	}
	return fmt.Errorf("%w: %s(测试请用 swapCommandRunner 注入替身;真机探针须显式放行)", errSystemCommandRefused, name)
}
