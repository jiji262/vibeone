//go:build windows

package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"cursor/internal/appdata"
	"golang.org/x/sys/windows"
)

const leaderMutexPrefix = `Global\VibeOne-UsageAgent-`

func leaderMutexName(sid, path string) string {
	digest := sha256.Sum256([]byte(sid + "\x00" + filepath.Clean(path)))
	return leaderMutexPrefix + hex.EncodeToString(digest[:16])
}

func acquireOSLeader(path string) (*Leader, error) {
	if err := validateWindowsLeaderPath(path); err != nil {
		return nil, err
	}
	sid, err := currentProcessSID()
	if err != nil {
		return nil, err
	}
	name := leaderMutexName(sid, path)
	handle, err := createCurrentUserMutex(name, sid)
	if err != nil {
		return nil, err
	}
	result, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, fmt.Errorf("wait for usage agent mutex: %w", err)
	}
	if result == uint32(windows.WAIT_TIMEOUT) {
		_ = windows.CloseHandle(handle)
		return nil, ErrLeaderAlreadyRunning
	}
	if result != windows.WAIT_OBJECT_0 && result != windows.WAIT_ABANDONED {
		_ = windows.CloseHandle(handle)
		return nil, fmt.Errorf("wait for usage agent mutex returned %d", result)
	}
	return newLeader(path, func() error { return releaseWindowsLeader(handle) })
}

func validateWindowsLeaderPath(path string) error {
	relative, ok := usageRelativePath(path)
	if !ok {
		return nil
	}
	if err := appdata.EnsureUsageSubdir("."); err != nil {
		return err
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDWR|os.O_CREATE, appdata.UsageFileMode())
	if err != nil {
		return err
	}
	return file.Close()
}

func createCurrentUserMutex(name, sid string) (windows.Handle, error) {
	descriptor, err := windows.SecurityDescriptorFromString(currentUserSDDL(sid))
	if err != nil {
		return 0, fmt.Errorf("create usage mutex security descriptor: %w", err)
	}
	namePointer, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, fmt.Errorf("encode usage mutex name: %w", err)
	}
	attributes := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	}
	handle, err := windows.CreateMutex(attributes, false, namePointer)
	if err != nil && err != windows.ERROR_ALREADY_EXISTS {
		return 0, fmt.Errorf("create usage agent mutex: %w", err)
	}
	return handle, nil
}

func releaseWindowsLeader(handle windows.Handle) error {
	releaseErr := windows.ReleaseMutex(handle)
	closeErr := windows.CloseHandle(handle)
	if releaseErr != nil {
		return fmt.Errorf("release usage agent mutex: %w", releaseErr)
	}
	return closeErr
}
