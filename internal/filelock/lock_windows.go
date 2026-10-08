//go:build windows

package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	lockShareMode  = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	lockFileAccess = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.READ_CONTROL | windows.WRITE_DAC
)

func acquireContextOS(ctx context.Context, path string) (func() error, error) {
	file, err := openLockPathWindows(path)
	if err != nil {
		return nil, err
	}
	release, err := acquireFileContextOS(ctx, file)
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		_ = release()
		return nil, fmt.Errorf("close source lock file: %w", closeErr)
	}
	return release, nil
}

func acquireFileContextOS(ctx context.Context, source *os.File) (func() error, error) {
	file, duplicate, err := duplicateLockFileWindows(source)
	if err != nil {
		return nil, err
	}
	overlapped := &windows.Overlapped{}
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	for {
		err = windows.LockFileEx(duplicate, flags, 0, 1, 0, overlapped)
		if err == nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				_ = unlockAndCloseWindows(file, overlapped)
				return nil, ctxErr
			}
			return func() error { return unlockAndCloseWindows(file, overlapped) }, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			_ = file.Close()
			return nil, fmt.Errorf("acquire file lock: %w", err)
		}
		if err := waitForFileLockRetry(ctx); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
}

// tryAcquireFileOS 只做一次 FAIL_IMMEDIATELY 的 LockFileEx:ERROR_LOCK_VIOLATION 归为 ErrLocked,其余照常包装。
func tryAcquireFileOS(source *os.File) (func() error, error) {
	file, duplicate, err := duplicateLockFileWindows(source)
	if err != nil {
		return nil, err
	}
	overlapped := &windows.Overlapped{}
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	if err := windows.LockFileEx(duplicate, flags, 0, 1, 0, overlapped); err != nil {
		_ = file.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("acquire file lock: %w", err)
	}
	return func() error { return unlockAndCloseWindows(file, overlapped) }, nil
}

func duplicateLockFileWindows(source *os.File) (*os.File, windows.Handle, error) {
	var duplicate windows.Handle
	process := windows.CurrentProcess()
	err := windows.DuplicateHandle(process, windows.Handle(source.Fd()), process, &duplicate, 0, false, windows.DUPLICATE_SAME_ACCESS)
	if err != nil {
		return nil, 0, fmt.Errorf("duplicate lock file: %w", err)
	}
	file := os.NewFile(uintptr(duplicate), source.Name())
	if err := validateRegularHandle(duplicate); err != nil {
		_ = file.Close()
		return nil, 0, err
	}
	return file, duplicate, nil
}

func openLockPathWindows(path string) (*os.File, error) {
	root, parts, err := splitWindowsLockPath(path)
	if err != nil {
		return nil, err
	}
	parent, err := openWindowsRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(parent) }()
	for _, part := range parts[:len(parts)-1] {
		next, openErr := ntOpenLockChild(parent, part, true)
		if openErr != nil {
			return nil, fmt.Errorf("open lock directory %q: %w", part, openErr)
		}
		windows.CloseHandle(parent)
		parent = next
	}
	handle, err := ntOpenLockChild(parent, parts[len(parts)-1], false)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := restrictLockDACL(handle); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func splitWindowsLockPath(path string) (string, []string, error) {
	volume := filepath.VolumeName(path)
	if volume == "" {
		return "", nil, fmt.Errorf("lock path has no volume")
	}
	remainder := strings.TrimLeft(strings.TrimPrefix(path, volume), `\/`)
	parts := strings.FieldsFunc(remainder, func(r rune) bool { return r == '\\' || r == '/' })
	if len(parts) == 0 {
		return "", nil, fmt.Errorf("lock path has no file name")
	}
	for _, part := range parts {
		if !validWindowsLockPart(part) {
			return "", nil, fmt.Errorf("invalid lock path component %q", part)
		}
	}
	return volume + `\`, parts, nil
}

func validWindowsLockPart(part string) bool {
	return part != "" && part != "." && part != ".." &&
		!strings.ContainsAny(part, `<>:"|?*`) && !strings.HasSuffix(part, ".") && !strings.HasSuffix(part, " ")
}

func extendedWindowsPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) {
		return path
	}
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(path, `\\`)
	}
	return `\\?\` + path
}

func unlockAndCloseWindows(file *os.File, overlapped *windows.Overlapped) error {
	handle := windows.Handle(file.Fd())
	unlockErr := windows.UnlockFileEx(handle, 0, 1, 0, overlapped)
	closeErr := file.Close()
	if unlockErr != nil {
		return fmt.Errorf("release file lock: %w", unlockErr)
	}
	return closeErr
}
