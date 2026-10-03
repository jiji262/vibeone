//go:build linux && (arm64 || riscv64 || loong64)

package logger

import (
	"os"

	"golang.org/x/sys/unix"
)

// 这几个 linux 架构没有 dup2 系统调用，只能用 dup3（flags 传 0 时语义相同）。
func dupToStderr(fd int) error {
	return unix.Dup3(fd, int(os.Stderr.Fd()), 0)
}
