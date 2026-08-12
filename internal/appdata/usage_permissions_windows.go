//go:build windows

package appdata

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func ensureUsageDirectory(path string) error {
	relative, err := filepath.Rel(UsageDataRootPath(), path)
	if err != nil || filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("usage path escapes root: %s", path)
	}
	if relative == "." {
		return ensureAssistantLayout()
	}
	return EnsureUsageSubdir(relative)
}

var openUsagePathHandle = openUsageDirectoryHandle
var getUsageHandleAttributes = usageHandleAttributes
var closeUsageHandle = windows.CloseHandle

func openUsageDirectoryHandle(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

func usageHandleAttributes(handle windows.Handle) (uint32, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return 0, err
	}
	return info.FileAttributes, nil
}

var getUsageFinalPath = usageFinalPath

func usageFinalPath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, 1024)
	for {
		length, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil {
			return "", err
		}
		if int(length) < len(buffer) {
			return windows.UTF16ToString(buffer[:length]), nil
		}
		buffer = make([]uint16, length+1)
	}
}

func rejectUsageReparseAncestors(path string) error {
	ancestors, err := usagePathAncestors(path)
	if err != nil {
		return err
	}
	for _, candidate := range ancestors {
		handle, err := openUsagePathHandle(candidate)
		if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND {
			continue
		}
		if err != nil {
			return err
		}
		attributes, attrErr := getUsageHandleAttributes(handle)
		closeErr := closeUsageHandle(handle)
		if attrErr != nil {
			return attrErr
		}
		if closeErr != nil {
			return closeErr
		}
		if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("usage path is a reparse point: %s", candidate)
		}
	}
	return nil
}

func usagePathAncestors(path string) ([]string, error) {
	ancestors := []string{RootDir()}
	relative, err := filepath.Rel(RootDir(), path)
	if err != nil || filepath.IsAbs(relative) {
		return nil, fmt.Errorf("usage path escapes root: %s", path)
	}
	current := RootDir()
	for _, part := range splitPath(relative) {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("usage path escapes root: %s", path)
		}
		current = filepath.Join(current, part)
		ancestors = append(ancestors, current)
	}
	return ancestors, nil
}

func splitPath(path string) []string {
	if path == "." || path == "" {
		return nil
	}
	return strings.Split(path, string(filepath.Separator))
}

func restrictUsagePathToCurrentUser(path string) error {
	if err := rejectUsageReparseAncestors(path); err != nil {
		return err
	}
	handle, err := openUsagePathHandle(path)
	if err != nil {
		return err
	}
	defer closeUsageHandle(handle)
	attributes, err := getUsageHandleAttributes(handle)
	if err != nil {
		return err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("usage path is a reparse point: %s", path)
	}
	finalPath, err := getUsageFinalPath(handle)
	if err != nil {
		return err
	}
	if !usagePathWithinRoot(UsageDataRootPath(), finalPath) {
		return fmt.Errorf("usage path resolves outside usage root: %s", path)
	}
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(usageDACLSDDL(sid))
	if err != nil {
		return fmt.Errorf("create current-user DACL: %w", err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return fmt.Errorf("read current-user DACL: %w", err)
	}
	return windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}

func currentUserSID() (string, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// EnsureUsageFilePermissions applies the current-user-only DACL to a usage file.
func EnsureUsageFilePermissions(path string) error { return restrictUsagePathToCurrentUser(path) }

func usageDACLSDDL(sid string) string { return "D:P(A;OICI;GA;;;" + sid + ")" }

func usagePathWithinRoot(root, target string) bool {
	root = normalizeUsageWindowsPath(root)
	target = normalizeUsageWindowsPath(target)
	relative, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(relative) {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

func normalizeUsageWindowsPath(path string) string {
	path = strings.TrimPrefix(path, `\\?\`)
	return strings.ToLower(filepath.Clean(path))
}
