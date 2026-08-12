//go:build windows

package legacy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func openVerified(path string) (*os.File, error) {
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(absolute)
	parts := strings.Split(strings.TrimPrefix(absolute[len(volume):], string(filepath.Separator)), string(filepath.Separator))
	parent, err := openNTPath("\\??\\"+volume+string(filepath.Separator), 0, true)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(parent)
	for _, part := range parts[:len(parts)-1] {
		next, err := openNTPath(part, parent, true)
		_ = windows.CloseHandle(parent)
		if err != nil {
			return nil, err
		}
		parent = next
	}
	file, err := openNTPath(parts[len(parts)-1], parent, false)
	if err != nil {
		return nil, err
	}
	return regularHandle(file, absolute)
}

func openNTPath(name string, parent windows.Handle, directory bool) (windows.Handle, error) {
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	oa := &windows.OBJECT_ATTRIBUTES{Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), ObjectName: objectName, RootDirectory: parent, Attributes: windows.OBJ_CASE_INSENSITIVE}
	options := uint32(windows.FILE_OPEN_REPARSE_POINT)
	if directory {
		options |= windows.FILE_DIRECTORY_FILE
	} else {
		options |= windows.FILE_NON_DIRECTORY_FILE
	}
	var iosb windows.IO_STATUS_BLOCK
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, windows.GENERIC_READ|windows.FILE_READ_ATTRIBUTES, oa, &iosb, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, options, 0, 0)
	if err != nil {
		return 0, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		_ = windows.CloseHandle(handle)
		return 0, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(handle)
		return 0, errUnsafeFile
	}
	return handle, nil
}

func regularHandle(handle windows.Handle, path string) (*os.File, error) {
	file := os.NewFile(uintptr(handle), path)
	if file == nil {
		_ = windows.CloseHandle(handle)
		return nil, errors.New("wrap legacy usage handle")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		return nil, errUnsafeFile
	}
	return file, nil
}

func openedFileIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
