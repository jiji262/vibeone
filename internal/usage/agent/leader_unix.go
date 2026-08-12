//go:build !windows

package agent

import (
	"errors"
	"fmt"
	"os"

	"cursor/internal/appdata"
	"golang.org/x/sys/unix"
)

func acquireOSLeader(path string) (*Leader, error) {
	file, err := openUnixLeader(path)
	if err != nil {
		return nil, fmt.Errorf("open usage agent leader lock: %w", err)
	}
	if err := validateUnixToken(file); err != nil {
		_ = file.Close()
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrLeaderAlreadyRunning
		}
		return nil, fmt.Errorf("acquire usage agent leader lock: %w", err)
	}
	return newLeader(path, func() error { return releaseUnixLeader(file) })
}

func openUnixLeader(path string) (*os.File, error) {
	flags := os.O_RDWR | os.O_CREATE
	if relative, ok := usageRelativePath(path); ok {
		if err := appdata.EnsureUsageSubdir("."); err != nil {
			return nil, err
		}
		return appdata.SecureOpenFile(relative, flags, appdata.UsageFileMode())
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	if file == nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("open usage agent leader lock")
	}
	return file, nil
}

func releaseUnixLeader(file *os.File) error {
	unlockErr := unix.Flock(int(file.Fd()), unix.LOCK_UN)
	closeErr := file.Close()
	if unlockErr != nil {
		return fmt.Errorf("release usage agent leader lock: %w", unlockErr)
	}
	return closeErr
}
