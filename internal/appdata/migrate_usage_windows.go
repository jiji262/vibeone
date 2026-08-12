//go:build windows

package appdata

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// migrateLegacyAssistantHome atomically moves one trusted directory handle inside HOME.
func migrateLegacyAssistantHome() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	homeHandle, err := openUsageBootstrapHome(home)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(homeHandle)
	rootName, err := usageRootName(home)
	if err != nil {
		return err
	}
	exists, err := assistantDirectoryExists(homeHandle, rootName, home)
	if err != nil || exists {
		return err
	}
	for _, legacy := range legacyRootDirs() {
		exists, err := assistantDirectoryExists(homeHandle, rootName, home)
		if err != nil || exists {
			return err
		}
		moved, err := renameLegacyDirectory(homeHandle, filepath.Base(legacy), rootName, home)
		if err != nil || moved {
			return err
		}
	}
	return nil
}

func assistantDirectoryExists(home windows.Handle, name, trustedRoot string) (bool, error) {
	handle, err := ntOpenAssistantDirectoryExisting(home, name, trustedRoot, false)
	if err == nil {
		windows.CloseHandle(handle)
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func renameLegacyDirectory(home windows.Handle, source, target, trustedRoot string) (bool, error) {
	handle, err := ntOpenAssistantDirectoryExisting(home, source, trustedRoot, true)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(handle)
	if err := renameUsageHandleNoReplace(handle, home, target); err != nil {
		if errors.Is(err, os.ErrExist) {
			exists, targetErr := assistantDirectoryExists(home, target, trustedRoot)
			if targetErr == nil && exists {
				return false, nil
			}
			if targetErr != nil {
				return false, targetErr
			}
		}
		return false, err
	}
	return true, nil
}

func ntOpenAssistantDirectoryExisting(parent windows.Handle, name, root string, rename bool) (windows.Handle, error) {
	access := uint32(windows.FILE_GENERIC_READ | windows.READ_CONTROL)
	if rename {
		access |= windows.DELETE
	}
	return ntOpenUsageChild(usageNTChildOptions{
		Parent: parent, Name: name, Access: access, Disposition: windows.FILE_OPEN,
		Kind: windows.FILE_DIRECTORY_FILE, ValidationRoot: root,
	})
}
