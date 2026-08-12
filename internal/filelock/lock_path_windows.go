//go:build windows

package filelock

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const lockDirectoryAccess = windows.FILE_LIST_DIRECTORY | windows.FILE_TRAVERSE |
	windows.FILE_READ_ATTRIBUTES | windows.FILE_APPEND_DATA | windows.SYNCHRONIZE

func openWindowsRoot(root string) (windows.Handle, error) {
	pointer, err := windows.UTF16PtrFromString(extendedWindowsPath(root))
	if err != nil {
		return 0, err
	}
	handle, err := openWindowsRootWithAccess(pointer, lockDirectoryAccess)
	if err != nil {
		readAccess := uint32(windows.FILE_LIST_DIRECTORY | windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
		handle, err = openWindowsRootWithAccess(pointer, readAccess)
	}
	if err != nil {
		return 0, fmt.Errorf("open lock volume root: %w", err)
	}
	if err := validateNoReparse(handle); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func openWindowsRootWithAccess(path *uint16, access uint32) (windows.Handle, error) {
	return windows.CreateFile(path, access, lockShareMode, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func ntOpenLockChild(parent windows.Handle, name string, directory bool) (windows.Handle, error) {
	attributes, err := lockObjectAttributes(parent, name)
	if err != nil {
		return 0, err
	}
	handle, err := ntCreateLockChild(attributes, directory, true)
	if err != nil && directory {
		handle, err = ntCreateLockChild(attributes, true, false)
	}
	return handle, err
}

func lockObjectAttributes(parent windows.Handle, name string) (*windows.OBJECT_ATTRIBUTES, error) {
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	descriptor, err := currentUserSecurityDescriptor()
	if err != nil {
		return nil, err
	}
	return &windows.OBJECT_ATTRIBUTES{
		Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), RootDirectory: parent,
		ObjectName: objectName, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
		SecurityDescriptor: descriptor,
	}, nil
}

func ntCreateLockChild(attributes *windows.OBJECT_ATTRIBUTES, directory, create bool) (windows.Handle, error) {
	access, disposition, options, fileAttributes := lockChildOptions(directory, create)
	var status windows.IO_STATUS_BLOCK
	var allocation int64
	var handle windows.Handle
	err := windows.NtCreateFile(&handle, access, attributes, &status, &allocation, fileAttributes,
		lockShareMode, disposition, options|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return 0, err
	}
	if err := validateNoReparse(handle); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func lockChildOptions(directory, create bool) (uint32, uint32, uint32, uint32) {
	if !directory {
		return lockFileAccess, windows.FILE_OPEN_IF, windows.FILE_NON_DIRECTORY_FILE, windows.FILE_ATTRIBUTE_NORMAL
	}
	access := uint32(lockDirectoryAccess)
	disposition := uint32(windows.FILE_OPEN_IF)
	if !create {
		access = windows.FILE_LIST_DIRECTORY | windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
		disposition = windows.FILE_OPEN
	}
	return access, disposition, windows.FILE_DIRECTORY_FILE, windows.FILE_ATTRIBUTE_DIRECTORY
}

func validateNoReparse(handle windows.Handle) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return fmt.Errorf("inspect lock path: %w", err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("lock path is a reparse point")
	}
	return nil
}

func validateRegularHandle(handle windows.Handle) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return fmt.Errorf("inspect lock file: %w", err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("lock path is a reparse point")
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return fmt.Errorf("lock path is not a regular file")
	}
	return nil
}

func restrictLockDACL(handle windows.Handle) error {
	descriptor, err := currentUserSecurityDescriptor()
	if err != nil {
		return err
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	flags := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, flags, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("restrict lock file DACL: %w", err)
	}
	return nil
}

func currentUserSecurityDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	sid, err := currentUserSID()
	if err != nil {
		return nil, err
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, fmt.Errorf("create current-user lock DACL: %w", err)
	}
	return descriptor, nil
}

func currentUserSID() (string, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return "", fmt.Errorf("open process token: %w", err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("read process user: %w", err)
	}
	return user.User.Sid.String(), nil
}
