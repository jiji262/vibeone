//go:build windows

package filelock

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var getProcessHandleCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")

func lockProcessResourceCount() (int, bool) {
	var count uint32
	ok, _, _ := getProcessHandleCount.Call(
		uintptr(windows.CurrentProcess()),
		uintptr(unsafe.Pointer(&count)),
	)
	return int(count), ok != 0
}
