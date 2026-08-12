//go:build windows

package appdata

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// EnsureUsageSubdir creates an owner-only directory below UsageDataRootPath.
func EnsureUsageSubdir(relativeDir string) error {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return err
	}
	if err := ensureAssistantLayout(); err != nil {
		return err
	}
	current, err := secureUsageRootHandle()
	if err != nil {
		return err
	}
	for _, part := range parts {
		next, err := ntOpenUsageDirectory(current, part, true)
		if err != nil {
			windows.CloseHandle(current)
			return err
		}
		windows.CloseHandle(current)
		current = next
	}
	windows.CloseHandle(current)
	return nil
}

// SecureOpenFile opens a regular file beneath UsageDataRootPath without links.
func SecureOpenFile(relativePath string, flag int, _ os.FileMode) (*os.File, error) {
	path, err := secureUsageWindowsPath(relativePath, false)
	if err != nil {
		return nil, err
	}
	parent, name, err := secureUsageParentHandle(relativePath)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(parent)
	handle, err := ntOpenUsageFile(parent, name, flag)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), path)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("usage path is not a regular file")
	}
	return file, nil
}

// SecureCreateTemp creates an exclusive owner-only file below a usage subdirectory.
func SecureCreateTemp(relativeDir, pattern string) (*os.File, string, error) {
	if err := EnsureUsageSubdir(relativeDir); err != nil {
		return nil, "", err
	}
	for range 32 {
		name, err := secureUsageWindowsTempName(pattern)
		if err != nil {
			return nil, "", err
		}
		relative := filepath.Join(relativeDir, name)
		file, err := SecureOpenFile(relative, os.O_RDWR|os.O_CREATE|os.O_EXCL, UsageFileMode())
		if os.IsExist(err) || usageNTNameExists(err) {
			continue
		}
		return file, relative, err
	}
	return nil, "", fmt.Errorf("create secure usage temp: exhausted names")
}

// FinalizeUsageAtomic replaces a usage file and persists its parent directory.
func FinalizeUsageAtomic(tempRelative, finalRelative string) error {
	if _, err := secureUsageWindowsPath(tempRelative, false); err != nil {
		return err
	}
	if _, err := secureUsageWindowsPath(finalRelative, false); err != nil {
		return err
	}
	tempParent, tempName, err := secureUsageParentHandle(tempRelative)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(tempParent)
	targetParent, targetName, err := secureUsageParentHandle(finalRelative)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(targetParent)
	tempHandle, err := ntOpenUsageFile(tempParent, tempName, os.O_RDWR)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(tempHandle)
	if err := windows.FlushFileBuffers(tempHandle); err != nil {
		return err
	}
	return renameUsageHandle(tempHandle, targetParent, targetName)
}

// PublishUsageAtomicNoReplace publishes a temp file only when the target is absent.
func PublishUsageAtomicNoReplace(tempRelative, finalRelative string) error {
	if _, err := secureUsageWindowsPath(tempRelative, false); err != nil {
		return err
	}
	if _, err := secureUsageWindowsPath(finalRelative, false); err != nil {
		return err
	}
	tempParent, tempName, err := secureUsageParentHandle(tempRelative)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(tempParent)
	targetParent, targetName, err := secureUsageParentHandle(finalRelative)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(targetParent)
	tempHandle, err := ntOpenUsageFile(tempParent, tempName, os.O_RDWR)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(tempHandle)
	if err := windows.FlushFileBuffers(tempHandle); err != nil {
		return err
	}
	if err := linkUsageHandle(tempHandle, targetParent, targetName); err != nil {
		return err
	}
	return deleteUsageHandle(tempHandle)
}

// SecureRemove removes a regular file beneath UsageDataRootPath without links.
func SecureRemove(relativePath string) error {
	if _, err := secureUsageWindowsPath(relativePath, false); err != nil {
		return err
	}
	parent, name, err := secureUsageParentHandle(relativePath)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	handle, err := ntOpenUsageFile(parent, name, os.O_RDWR)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return deleteUsageHandle(handle)
}

// SecureReadDir lists a directory below UsageDataRootPath without following links.
func SecureReadDir(relativeDir string) ([]os.DirEntry, error) {
	handle, err := secureUsageDirectoryHandle(relativeDir)
	if err != nil {
		return nil, err
	}
	path, _ := secureUsageWindowsPath(relativeDir, true)
	dir := os.NewFile(uintptr(handle), path)
	entries, err := dir.ReadDir(-1)
	closeErr := dir.Close()
	if err != nil {
		return nil, err
	}
	return entries, closeErr
}

// SyncUsageDirectory verifies the directory remains private; Windows writes are durable by handle.
func SyncUsageDirectory(relativeDir string) error {
	handle, err := secureUsageDirectoryHandle(relativeDir)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return windows.FlushFileBuffers(handle)
}

func secureUsageWindowsPath(relativePath string, allowRoot bool) (string, error) {
	if filepath.IsAbs(relativePath) || filepath.Clean(relativePath) != relativePath {
		return "", fmt.Errorf("usage path must be a clean relative descendant: %q", relativePath)
	}
	if relativePath == "." && allowRoot {
		return UsageDataRootPath(), nil
	}
	if relativePath == "" || relativePath == "." || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid usage path %q", relativePath)
	}
	return filepath.Join(UsageDataRootPath(), relativePath), nil
}

func secureUsageWindowsTempName(pattern string) (string, error) {
	if pattern == "" || strings.ContainsAny(pattern, `/\\`) {
		return "", fmt.Errorf("invalid usage temp pattern %q", pattern)
	}
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%x", pattern, bytes), nil
}

func validateSecureUsageHandle(handle windows.Handle, path string) error {
	attributes, err := usageHandleAttributes(handle)
	if err != nil {
		return err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("usage path is a reparse point: %s", path)
	}
	finalPath, err := usageFinalPath(handle)
	if err != nil {
		return err
	}
	if !usagePathWithinRoot(UsageDataRootPath(), finalPath) {
		return fmt.Errorf("usage path resolves outside usage root: %s", path)
	}
	return applyUsageDACL(handle)
}

func applyUsageDACL(handle windows.Handle) error {
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(usageDACLSDDL(sid))
	if err != nil {
		return err
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
