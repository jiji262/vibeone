//go:build windows

package claude

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsFileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	Reserved                                                uint32
}

func openedFileStamp(file *os.File) string {
	var basic windowsFileBasicInfo
	handle := windows.Handle(file.Fd())
	err := windows.GetFileInformationByHandleEx(
		handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic)),
	)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d", basic.ChangeTime)
}
