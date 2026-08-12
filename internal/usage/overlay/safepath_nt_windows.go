//go:build windows

package overlay

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

type overlayRenameInformation struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

func (info *overlayRenameInformation) fileNameSlice() []uint16 {
	length := int(info.FileNameLength / 2)
	return (*[windows.MAX_LONG_PATH]uint16)(unsafe.Pointer(&info.FileName[0]))[:length:length]
}

func openOverlayAnchor(path string) (windows.Handle, error) {
	pointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateFile(pointer, windows.FILE_GENERIC_READ|windows.FILE_TRAVERSE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, err
	}
	if err := validateOverlayHandle(handle, true); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func ntOpenOverlayDirectory(parent windows.Handle, name string, create bool) (windows.Handle, error) {
	disposition := uint32(windows.FILE_OPEN)
	if create {
		disposition = windows.FILE_OPEN_IF
	}
	return ntOpenOverlayChild(parent, name, windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE|windows.WRITE_DAC,
		disposition, windows.FILE_DIRECTORY_FILE)
}

func ntOpenOverlayFile(parent windows.Handle, name string, disposition, access uint32) (windows.Handle, error) {
	return ntOpenOverlayChild(parent, name, access|windows.READ_CONTROL, disposition, windows.FILE_NON_DIRECTORY_FILE)
}

func ntOpenOverlayChild(parent windows.Handle, name string, access, disposition, kind uint32) (windows.Handle, error) {
	if name == "" || name == "." || name == ".." {
		return 0, fmt.Errorf("invalid overlay child name %q", name)
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})),
		RootDirectory: parent, ObjectName: objectName, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	var status windows.IO_STATUS_BLOCK
	var allocation int64
	var handle windows.Handle
	fileAttributes := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if kind == windows.FILE_DIRECTORY_FILE {
		fileAttributes = windows.FILE_ATTRIBUTE_DIRECTORY
	}
	err = windows.NtCreateFile(&handle, access, &attributes, &status, &allocation, fileAttributes,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, disposition,
		kind|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return 0, err
	}
	if err := validateOverlayHandle(handle, kind == windows.FILE_DIRECTORY_FILE); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func validateOverlayHandle(handle windows.Handle, directory bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("overlay path is a reparse point")
	}
	isDirectory := info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	if isDirectory != directory {
		return fmt.Errorf("overlay path has unexpected file type")
	}
	return nil
}

func renameOverlayHandle(source, targetParent windows.Handle, targetName string, replace bool) error {
	buffer, err := overlayRenameBuffer(targetParent, targetName, replace)
	if err != nil {
		return err
	}
	var status windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(source, &status, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation)
}

func overlayRenameBuffer(parent windows.Handle, name string, replace bool) ([]byte, error) {
	encoded, err := windows.UTF16FromString(name)
	if err != nil {
		return nil, err
	}
	nameLength := (len(encoded) - 1) * 2
	var sample overlayRenameInformation
	buffer := make([]byte, int(unsafe.Offsetof(sample.FileName))+nameLength)
	info := (*overlayRenameInformation)(unsafe.Pointer(&buffer[0]))
	if replace {
		info.ReplaceIfExists = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	}
	info.RootDirectory = parent
	info.FileNameLength = uint32(nameLength)
	copy(info.fileNameSlice(), encoded[:len(encoded)-1])
	return buffer, nil
}

func deleteOverlayHandle(handle windows.Handle) error {
	buffer := []byte{1}
	var status windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(handle, &status, &buffer[0], uint32(len(buffer)), windows.FileDispositionInformation)
}

func applyCurrentUserDACL(handle windows.Handle) error {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

func isNTExists(err error) bool {
	return errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) || errors.Is(err, os.ErrExist)
}

func isNTNotExist(err error) bool {
	return errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) || errors.Is(err, windows.STATUS_OBJECT_PATH_NOT_FOUND) || errors.Is(err, os.ErrNotExist)
}

func normalizeNTNotExist(err error) error {
	if isNTNotExist(err) {
		return fmt.Errorf("%w: %v", os.ErrNotExist, err)
	}
	return err
}
