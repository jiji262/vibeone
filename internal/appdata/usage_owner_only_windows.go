//go:build windows

package appdata

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenUsageFileOwnerOnly opens and validates an existing regular usage file.
func OpenUsageFileOwnerOnly(relativePath string) (*os.File, error) {
	parts, err := secureUsageParts(relativePath, false)
	if err != nil {
		return nil, err
	}
	parent := "."
	if len(parts) > 1 {
		parent = filepath.Join(parts[:len(parts)-1]...)
	}
	parentHandle, err := openUsageOwnerOnlyDirectory(parent)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(parentHandle)
	handle, err := ntOpenUsageChild(usageNTChildOptions{
		Parent: parentHandle, Name: parts[len(parts)-1],
		Access:      windows.FILE_GENERIC_READ | windows.READ_CONTROL,
		Disposition: windows.FILE_OPEN, Kind: windows.FILE_NON_DIRECTORY_FILE,
		ValidationRoot: UsageDataRootPath(),
	})
	if err != nil {
		return nil, err
	}
	if err := validateUsageOwnerOnlyHandle(handle); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	return os.NewFile(uintptr(handle), filepath.Join(UsageDataRootPath(), relativePath)), nil
}

// ValidateUsageFileOwnerOnly verifies an already-open usage file without repairing it.
func ValidateUsageFileOwnerOnly(file *os.File) error {
	if file == nil {
		return fmt.Errorf("usage file is required")
	}
	return validateUsageOwnerOnlyHandle(windows.Handle(file.Fd()))
}

// ValidateUsageDirectoryOwnerOnly verifies a no-reparse usage directory.
func ValidateUsageDirectoryOwnerOnly(relativeDir string) error {
	handle, err := openUsageOwnerOnlyDirectory(relativeDir)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return validateUsageOwnerOnlyHandle(handle)
}

func openUsageOwnerOnlyDirectory(relativeDir string) (windows.Handle, error) {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return 0, err
	}
	rootPath := UsageDataRootPath()
	current, err := openUsageDirectoryHandle(rootPath)
	if err != nil {
		return 0, err
	}
	if err := validateOwnerOnlyUsageRoot(current, rootPath); err != nil {
		windows.CloseHandle(current)
		return 0, err
	}
	for _, part := range parts {
		next, openErr := ntOpenUsageChild(usageNTChildOptions{
			Parent: current, Name: part,
			Access:      windows.FILE_GENERIC_READ | windows.READ_CONTROL,
			Disposition: windows.FILE_OPEN, Kind: windows.FILE_DIRECTORY_FILE,
			ValidationRoot: rootPath,
		})
		windows.CloseHandle(current)
		if openErr != nil {
			return 0, openErr
		}
		if err := validateUsageOwnerOnlyHandle(next); err != nil {
			windows.CloseHandle(next)
			return 0, err
		}
		current = next
	}
	return current, nil
}

func validateOwnerOnlyUsageRoot(handle windows.Handle, path string) error {
	attributes, err := usageHandleAttributes(handle)
	if err != nil {
		return err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("usage path is a reparse point")
	}
	finalPath, err := usageFinalPath(handle)
	if err != nil {
		return err
	}
	if !usagePathWithinRoot(path, finalPath) {
		return fmt.Errorf("usage path resolves outside usage root")
	}
	return validateUsageOwnerOnlyHandle(handle)
}

func validateUsageOwnerOnlyHandle(handle windows.Handle) error {
	attributes, err := usageHandleAttributes(handle)
	if err != nil {
		return err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("usage path is a reparse point")
	}
	descriptor, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		return err
	}
	current, err := currentProcessUserSID()
	if err != nil {
		return err
	}
	if owner == nil || !owner.Equals(current) {
		return fmt.Errorf("usage path is not owned by current user")
	}
	control, _, err := descriptor.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("usage path DACL is not protected")
	}
	return validateCurrentUserOnlyDACL(descriptor, current)
}

func currentProcessUserSID() (*windows.SID, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return nil, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	return user.User.Sid.Copy()
}

func validateCurrentUserOnlyDACL(descriptor *windows.SECURITY_DESCRIPTOR, current *windows.SID) error {
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		return fmt.Errorf("usage path DACL is not current-user-only")
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		return err
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		return fmt.Errorf("usage path DACL contains unsupported ACE")
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !current.Equals(sid) {
		return fmt.Errorf("usage path DACL grants another principal")
	}
	return nil
}
