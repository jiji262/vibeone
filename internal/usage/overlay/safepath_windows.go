//go:build windows

package overlay

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const overlayTempAttempts = 32

func atomicWriteConfig(path string, data []byte) error {
	return atomicWriteConfigVerified(path, data, nil)
}

func atomicWriteConfigVerified(path string, data []byte, verify func() error) error {
	parent, name, err := openSafeParent(path, true)
	if err != nil {
		return fmt.Errorf("prepare overlay directory: %w", err)
	}
	defer windows.CloseHandle(parent)
	if err := verifyRegularChild(parent, name, true); err != nil {
		return err
	}
	temporary, temporaryName, err := createTempAt(parent)
	if err != nil {
		return fmt.Errorf("create overlay temporary file: %w", err)
	}
	defer removeChildIfPresent(parent, temporaryName)
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if verify != nil {
		if err := verify(); err != nil {
			temporary.Close()
			return err
		}
	}
	if err := renameOverlayHandle(windows.Handle(temporary.Fd()), parent, name, true); err != nil {
		temporary.Close()
		return fmt.Errorf("replace overlay file: %w", err)
	}
	return temporary.Close()
}

func openRegularNoFollow(path string) (*os.File, error) {
	parent, name, err := openSafeParent(path, false)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(parent)
	handle, err := ntOpenOverlayFile(parent, name, windows.FILE_OPEN, windows.FILE_GENERIC_READ)
	if err != nil {
		return nil, normalizeNTNotExist(err)
	}
	return os.NewFile(uintptr(handle), filepath.Base(path)), nil
}

func removeRegularNoFollow(path string) error {
	parent, name, err := openSafeParent(path, false)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	handle, err := ntOpenOverlayFile(parent, name, windows.FILE_OPEN, windows.DELETE|windows.FILE_GENERIC_WRITE)
	if err != nil {
		return normalizeNTNotExist(err)
	}
	defer windows.CloseHandle(handle)
	return deleteOverlayHandle(handle)
}

func openSafeParent(path string, create bool) (windows.Handle, string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return 0, "", err
	}
	anchor := safePathAnchor(absolute)
	current, err := openOverlayAnchor(anchor)
	if err != nil {
		return 0, "", err
	}
	parts, err := relativeParts(anchor, filepath.Dir(absolute))
	if err != nil {
		windows.CloseHandle(current)
		return 0, "", err
	}
	for _, part := range parts {
		next, openErr := ntOpenOverlayDirectory(current, part, create)
		windows.CloseHandle(current)
		if openErr != nil {
			return 0, "", normalizeNTNotExist(openErr)
		}
		current = next
	}
	return current, filepath.Base(absolute), nil
}

func createTempAt(parent windows.Handle) (*os.File, string, error) {
	for range overlayTempAttempts {
		bytes := make([]byte, 8)
		if _, err := rand.Read(bytes); err != nil {
			return nil, "", err
		}
		name := ".cursorhub-overlay-" + hex.EncodeToString(bytes)
		handle, err := ntOpenOverlayFile(parent, name, windows.FILE_CREATE,
			windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE|windows.DELETE|windows.WRITE_DAC)
		if isNTExists(err) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if err := applyCurrentUserDACL(handle); err != nil {
			windows.CloseHandle(handle)
			return nil, "", err
		}
		return os.NewFile(uintptr(handle), name), name, nil
	}
	return nil, "", fmt.Errorf("exhausted overlay temporary names")
}

func verifyRegularChild(parent windows.Handle, name string, missingOK bool) error {
	handle, err := ntOpenOverlayFile(parent, name, windows.FILE_OPEN, windows.FILE_GENERIC_READ)
	if missingOK && isNTNotExist(err) {
		return nil
	}
	if err != nil {
		return normalizeNTNotExist(err)
	}
	return windows.CloseHandle(handle)
}

func removeChildIfPresent(parent windows.Handle, name string) {
	handle, err := ntOpenOverlayFile(parent, name, windows.FILE_OPEN, windows.DELETE|windows.FILE_GENERIC_WRITE)
	if err != nil {
		return
	}
	_ = deleteOverlayHandle(handle)
	_ = windows.CloseHandle(handle)
}

func relativeParts(anchor, directory string) ([]string, error) {
	relative, err := filepath.Rel(anchor, directory)
	if err != nil || relative == ".." || filepath.IsAbs(relative) || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("overlay path escapes trusted anchor")
	}
	if relative == "." {
		return nil, nil
	}
	return strings.Split(relative, string(filepath.Separator)), nil
}

func safePathAnchor(path string) string {
	for _, candidate := range []string{userHome(), os.TempDir()} {
		if insidePath(candidate, path) {
			return filepath.Clean(candidate)
		}
	}
	volume := filepath.VolumeName(path)
	return volume + string(filepath.Separator)
}

func userHome() string {
	home, _ := os.UserHomeDir()
	return home
}

func insidePath(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && relative != ".." && !filepath.IsAbs(relative) && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
