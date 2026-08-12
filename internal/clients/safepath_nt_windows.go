//go:build windows

package clients

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

type clientRenameInformation struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

func (info *clientRenameInformation) fileNameSlice() []uint16 {
	length := int(info.FileNameLength / 2)
	return (*[windows.MAX_LONG_PATH]uint16)(unsafe.Pointer(&info.FileName[0]))[:length:length]
}

func openClientAnchor(path string) (windows.Handle, error) {
	pointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateFile(pointer, windows.FILE_GENERIC_READ|windows.FILE_TRAVERSE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, err
	}
	if err := validateClientHandle(handle, true); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func ntOpenClientDirectory(parent windows.Handle, name string, create bool) (windows.Handle, error) {
	disposition := uint32(windows.FILE_OPEN)
	if create {
		disposition = windows.FILE_OPEN_IF
	}
	return ntOpenClientChild(parent, name, windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE,
		disposition, windows.FILE_DIRECTORY_FILE)
}

func ntOpenClientFile(parent windows.Handle, name string, disposition, access uint32) (windows.Handle, error) {
	return ntOpenClientChild(parent, name, access|windows.READ_CONTROL, disposition, windows.FILE_NON_DIRECTORY_FILE)
}

func ntOpenClientChild(parent windows.Handle, name string, access, disposition, kind uint32) (windows.Handle, error) {
	if name == "" || name == "." || name == ".." {
		return 0, fmt.Errorf("非法客户端配置子路径 %q", name)
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{
		Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), RootDirectory: parent,
		ObjectName: objectName, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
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
	if err := validateClientHandle(handle, kind == windows.FILE_DIRECTORY_FILE); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func validateClientHandle(handle windows.Handle, directory bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("客户端配置路径是 reparse point")
	}
	isDirectory := info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	if isDirectory != directory {
		return fmt.Errorf("客户端配置路径类型不正确")
	}
	return nil
}

func renameClientHandle(source, targetParent windows.Handle, targetName string) error {
	buffer, err := clientRenameBuffer(targetParent, targetName)
	if err != nil {
		return err
	}
	var status windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(source, &status, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation)
}

func clientRenameBuffer(parent windows.Handle, name string) ([]byte, error) {
	encoded, err := windows.UTF16FromString(name)
	if err != nil {
		return nil, err
	}
	nameLength := (len(encoded) - 1) * 2
	var sample clientRenameInformation
	buffer := make([]byte, int(unsafe.Offsetof(sample.FileName))+nameLength)
	info := (*clientRenameInformation)(unsafe.Pointer(&buffer[0]))
	info.ReplaceIfExists = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.RootDirectory = parent
	info.FileNameLength = uint32(nameLength)
	copy(info.fileNameSlice(), encoded[:len(encoded)-1])
	return buffer, nil
}

func deleteClientHandle(handle windows.Handle) error {
	buffer := []byte{1}
	var status windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(handle, &status, &buffer[0], uint32(len(buffer)), windows.FileDispositionInformation)
}

func applyClientCurrentUserDACL(handle windows.Handle) error {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(clientCurrentUserSDDL(user.User.Sid.String()))
	if err != nil {
		return err
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}

func clientCurrentUserSDDL(sid string) string { return "D:P(A;;GA;;;" + sid + ")" }

func isClientNTExists(err error) bool {
	return errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) || errors.Is(err, os.ErrExist)
}

func isClientNTNotExist(err error) bool {
	return errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) ||
		errors.Is(err, windows.STATUS_OBJECT_PATH_NOT_FOUND) || errors.Is(err, os.ErrNotExist)
}

func normalizeClientNTNotExist(err error) error {
	if isClientNTNotExist(err) {
		return fmt.Errorf("%w: %v", os.ErrNotExist, err)
	}
	return err
}
