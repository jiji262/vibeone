//go:build !windows

package filelock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const directoryOpenFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

func acquireContextOS(ctx context.Context, path string) (func() error, error) {
	file, err := openLockPath(path)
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
	file, fd, err := duplicateLockFile(source)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				_ = unlockAndClose(file)
				return nil, ctxErr
			}
			return func() error { return unlockAndClose(file) }, nil
		}
		if err != unix.EWOULDBLOCK && err != unix.EAGAIN {
			_ = file.Close()
			return nil, fmt.Errorf("acquire flock: %w", err)
		}
		if err := waitForFileLockRetry(ctx); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
}

// tryAcquireFileOS 只做一次 LOCK_NB 的 flock:EWOULDBLOCK/EAGAIN 归为 ErrLocked,其余照常包装。
func tryAcquireFileOS(source *os.File) (func() error, error) {
	file, fd, err := duplicateLockFile(source)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if err == unix.EWOULDBLOCK || err == unix.EAGAIN {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("acquire flock: %w", err)
	}
	return func() error { return unlockAndClose(file) }, nil
}

func duplicateLockFile(source *os.File) (*os.File, int, error) {
	fd, err := unix.FcntlInt(source.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, -1, fmt.Errorf("duplicate lock file: %w", err)
	}
	file := os.NewFile(uintptr(fd), source.Name())
	if err := validateLockFD(fd); err != nil {
		_ = file.Close()
		return nil, -1, err
	}
	return file, fd, nil
}

func openLockPath(path string) (*os.File, error) {
	path = canonicalSystemAlias(path)
	parts := strings.Split(strings.TrimPrefix(path, string(filepath.Separator)), string(filepath.Separator))
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return nil, fmt.Errorf("lock path has no file name")
	}
	parent, err := unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open lock path anchor: %w", err)
	}
	defer func() { _ = unix.Close(parent) }()
	for _, part := range parts[:len(parts)-1] {
		next, openErr := openOrCreateDirectory(parent, part)
		if openErr != nil {
			return nil, fmt.Errorf("open lock directory %q: %w", part, openErr)
		}
		unix.Close(parent)
		parent = next
	}
	return openLockAt(parent, parts[len(parts)-1])
}

func canonicalSystemAlias(path string) string {
	for _, alias := range []string{"/var", "/tmp"} {
		if path != alias && !strings.HasPrefix(path, alias+string(filepath.Separator)) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(alias)
		if err == nil && resolved != alias {
			return filepath.Join(resolved, strings.TrimPrefix(path, alias))
		}
	}
	return path
}

func openOrCreateDirectory(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, directoryOpenFlags, 0)
	if err == nil {
		return fd, nil
	}
	if err != unix.ENOENT {
		return -1, err
	}
	if mkdirErr := unix.Mkdirat(parent, name, 0o700); mkdirErr != nil && mkdirErr != unix.EEXIST {
		return -1, mkdirErr
	}
	return unix.Openat(parent, name, directoryOpenFlags, 0)
}

func openLockAt(parent int, name string) (*os.File, error) {
	flags := unix.O_CREAT | unix.O_RDWR | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(parent, name, flags, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	file := os.NewFile(uintptr(fd), name)
	if err := validateLockFD(fd); err != nil {
		_ = file.Close()
		return nil, err
	}
	if err := unix.Fchmod(fd, 0o600); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("restrict lock file: %w", err)
	}
	return file, nil
}

func validateLockFD(fd int) error {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return fmt.Errorf("inspect lock file: %w", err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("lock path is not a regular file")
	}
	if int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("lock file is not owned by current user")
	}
	return nil
}

func unlockAndClose(file *os.File) error {
	unlockErr := unix.Flock(int(file.Fd()), unix.LOCK_UN)
	closeErr := file.Close()
	if unlockErr != nil {
		return fmt.Errorf("release flock: %w", unlockErr)
	}
	return closeErr
}
