//go:build darwin

package codex

import (
	"fmt"
	"os"
	"syscall"
)

func platformFileMetadata(_ string, info os.FileInfo) (string, string) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", ""
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino),
		fmt.Sprintf("%d:%d", stat.Ctimespec.Sec, stat.Ctimespec.Nsec)
}
