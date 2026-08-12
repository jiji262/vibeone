//go:build windows

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func prepareSQLitePath(path string) error {
	if matched, err := prepareProductionSQLitePath(path); matched {
		return err
	}
	directory := filepath.Dir(path)
	if err := rejectWindowsReparseChain(directory); err != nil {
		return err
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create usage database directory: %w", err)
	}
	if err := secureWindowsPath(directory, true, false); err != nil {
		return err
	}
	return secureWindowsPath(path, false, true)
}

func secureSQLiteFiles(path string) error {
	if matched, err := secureProductionSQLiteFiles(path); matched {
		return err
	}
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		if err := secureWindowsPath(candidate, false, false); err != nil {
			return err
		}
	}
	return nil
}

func secureWindowsPath(path string, directory, create bool) error {
	if err := rejectWindowsReparseChain(filepath.Dir(path)); err != nil {
		return err
	}
	handle, err := openWindowsUsageHandle(path, directory, create)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open usage database path %s: %w", path, err)
	}
	defer windows.CloseHandle(handle)
	if err := verifyWindowsUsageHandle(handle, path); err != nil {
		return err
	}
	return applyCurrentUserDACL(handle)
}

func openWindowsUsageHandle(path string, directory, create bool) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	access := uint32(windows.FILE_READ_ATTRIBUTES | windows.READ_CONTROL | windows.WRITE_DAC)
	creation := uint32(windows.OPEN_EXISTING)
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if directory {
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	} else {
		access |= windows.GENERIC_READ | windows.GENERIC_WRITE
	}
	if create {
		creation = windows.OPEN_ALWAYS
	}
	return windows.CreateFile(name, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, creation, flags, 0)
}

func verifyWindowsUsageHandle(handle windows.Handle, expected string) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("usage database path is a reparse point: %s", expected)
	}
	resolved, err := windowsFinalPath(handle)
	if err != nil {
		return err
	}
	if normalizeWindowsPath(resolved) != normalizeWindowsPath(expected) {
		return fmt.Errorf("usage database path resolves elsewhere: %s", expected)
	}
	return nil
}

func rejectWindowsReparseChain(path string) error {
	cleaned := filepath.Clean(path)
	volume := filepath.VolumeName(cleaned)
	if volume == "" {
		return fmt.Errorf("usage database path is not absolute: %s", path)
	}
	current := volume + string(filepath.Separator)
	rest := strings.TrimPrefix(cleaned[len(volume):], string(filepath.Separator))
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		handle, err := openWindowsUsageHandle(current, true, false)
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			continue
		}
		if err != nil {
			return err
		}
		verifyErr := verifyWindowsUsageHandle(handle, current)
		closeErr := windows.CloseHandle(handle)
		if verifyErr != nil {
			return verifyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func windowsFinalPath(handle windows.Handle) (string, error) {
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

func applyCurrentUserDACL(handle windows.Handle) error {
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;OICI;GA;;;" + sid + ")")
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

func normalizeWindowsPath(path string) string {
	return strings.ToLower(filepath.Clean(strings.TrimPrefix(path, `\\?\`)))
}
