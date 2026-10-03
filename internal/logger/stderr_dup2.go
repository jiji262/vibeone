//go:build darwin || (linux && !arm64 && !riscv64 && !loong64)

package logger

import (
	"os"

	"golang.org/x/sys/unix"
)

func dupToStderr(fd int) error {
	return unix.Dup2(fd, int(os.Stderr.Fd()))
}
