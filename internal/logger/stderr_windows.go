//go:build windows

package logger

import (
	"os"

	"golang.org/x/sys/windows"
)

// Windows 没有 dup2：既要换掉 runtime 用的 STD_ERROR_HANDLE，
// 也要换掉 Go 侧的 os.Stderr，否则两条路径会写到不同地方。
func redirectStderrTo(file *os.File) error {
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd())); err != nil {
		return err
	}
	os.Stderr = file
	return nil
}
