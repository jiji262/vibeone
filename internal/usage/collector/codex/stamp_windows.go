//go:build windows

package codex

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

type windowsFileIDInfo struct {
	VolumeSerialNumber uint64
	FileID             [16]byte
}

func platformFileMetadata(path string, expected os.FileInfo) (string, string) {
	file, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(expected, opened) {
		return "", ""
	}
	var basic windowsFileBasicInfo
	var identity windowsFileIDInfo
	handle := windows.Handle(file.Fd())
	if windows.GetFileInformationByHandleEx(handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil {
		return "", ""
	}
	if windows.GetFileInformationByHandleEx(handle, windows.FileIdInfo, (*byte)(unsafe.Pointer(&identity)), uint32(unsafe.Sizeof(identity))) != nil {
		return "", ""
	}
	return fmt.Sprintf("%d:%x", identity.VolumeSerialNumber, identity.FileID),
		fmt.Sprintf("%d", basic.ChangeTime)
}
