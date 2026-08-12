//go:build windows

package claude

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type openedKind int

const (
	openedDirectory openedKind = iota
	openedRegular
)

func openRoot(path string) (*os.File, error) {
	return openAbsolute(path, openedDirectory)
}

func openVerified(path string) (*os.File, error) {
	return openAbsolute(path, openedRegular)
}

func openDirectoryAt(parent *os.File, name string) (*os.File, error) {
	return openAt(parent, name, openedDirectory)
}

func openRegularAt(parent *os.File, name string) (*os.File, error) {
	return openAt(parent, name, openedRegular)
}

func openAbsolute(path string, kind openedKind) (*os.File, error) {
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(absolute)
	root, err := openVolumeRoot(volume + string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	parts := windowsPathParts(absolute, volume)
	current := root
	for index, part := range parts {
		nextKind := openedDirectory
		if index == len(parts)-1 {
			nextKind = kind
		}
		next, err := openAt(current, part, nextKind)
		_ = current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

func openVolumeRoot(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return wrapHandle(handle, path, openedDirectory)
}

func openAt(parent *os.File, name string, kind openedKind) (*os.File, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\\`) {
		return nil, errUnsafeFile
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attributes := &windows.OBJECT_ATTRIBUTES{
		Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), Attributes: windows.OBJ_CASE_INSENSITIVE,
		RootDirectory: windows.Handle(parent.Fd()), ObjectName: objectName,
	}
	options := uint32(windows.FILE_OPEN_REPARSE_POINT | windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_OPEN_FOR_BACKUP_INTENT)
	if kind == openedDirectory {
		options |= windows.FILE_DIRECTORY_FILE
	} else {
		options |= windows.FILE_NON_DIRECTORY_FILE
	}
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.FILE_GENERIC_READ, attributes, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_OPEN, options, 0, 0)
	if err != nil {
		return nil, err
	}
	return wrapHandle(handle, filepath.Join(parent.Name(), name), kind)
}

func wrapHandle(handle windows.Handle, path string, kind openedKind) (*os.File, error) {
	var identity windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &identity); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	if identity.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(handle)
		return nil, errUnsafeFile
	}
	file := os.NewFile(uintptr(handle), path)
	if file == nil {
		_ = windows.CloseHandle(handle)
		return nil, errors.New("wrap Claude file handle")
	}
	info, err := file.Stat()
	wantDirectory := kind == openedDirectory
	if err != nil || info.IsDir() != wantDirectory || (!wantDirectory && !info.Mode().IsRegular()) {
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		return nil, errUnsafeFile
	}
	return file, nil
}

func windowsPathParts(path, volume string) []string {
	relative := strings.TrimPrefix(path[len(volume):], string(filepath.Separator))
	if relative == "" {
		return nil
	}
	return strings.Split(relative, string(filepath.Separator))
}

func openedFileIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
