//go:build windows

package appdata

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func ensureAssistantLayout() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	homeHandle, err := openUsageBootstrapHome(home)
	if err != nil {
		return fmt.Errorf("open assistant home parent: %w", err)
	}
	defer windows.CloseHandle(homeHandle)
	rootName, err := usageRootName(home)
	if err != nil {
		return err
	}
	root, err := ntOpenAssistantDirectory(homeHandle, rootName, home)
	if err != nil {
		return fmt.Errorf("create assistant home: %w", err)
	}
	defer windows.CloseHandle(root)
	return ensureAssistantChildren(root, home)
}

func ensureAssistantChildren(root windows.Handle, home string) error {
	data, err := ntOpenAssistantDirectory(root, "data", home)
	if err != nil {
		return fmt.Errorf("create assistant directory data: %w", err)
	}
	defer windows.CloseHandle(data)
	for _, name := range []string{"history", "rules", "logs"} {
		handle, err := ntOpenAssistantDirectory(root, name, home)
		if err != nil {
			return fmt.Errorf("create assistant directory %s: %w", name, err)
		}
		windows.CloseHandle(handle)
	}
	return ensureUsageWindowsLayout(data)
}

func ensureUsageWindowsLayout(data windows.Handle) error {
	usage, err := ntOpenUsageDirectory(data, "usage", true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(usage)
	for _, path := range usageLayoutDirectories() {
		handle, err := ntOpenUsageDirectory(usage, filepath.Base(path), true)
		if err != nil {
			return fmt.Errorf("create usage directory %s: %w", path, err)
		}
		windows.CloseHandle(handle)
	}
	return nil
}

func openUsageBootstrapHome(home string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(home)
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, err
	}
	options := usageNTChildOptions{Name: home, ValidationRoot: home}
	if err := validateUsageNTChild(handle, options); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func ntOpenAssistantDirectory(parent windows.Handle, name, home string) (windows.Handle, error) {
	return ntOpenUsageChild(usageNTChildOptions{
		Parent: parent, Name: name, Access: windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.READ_CONTROL,
		Disposition: windows.FILE_OPEN_IF, Kind: windows.FILE_DIRECTORY_FILE,
		ValidationRoot: home,
	})
}

func usageRootName(home string) (string, error) {
	relative, err := filepath.Rel(home, RootDir())
	if err != nil || relative == "." || filepath.IsAbs(relative) || filepath.Dir(relative) != "." {
		return "", fmt.Errorf("assistant root escapes home: %s", RootDir())
	}
	return relative, nil
}
