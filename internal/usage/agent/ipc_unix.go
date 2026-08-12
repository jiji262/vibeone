//go:build !windows

package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cursor/internal/appdata"
	"golang.org/x/sys/unix"
)

func ListenIPC(paths IPCPaths) (net.Listener, error) {
	if err := paths.validateEndpoint(); err != nil {
		return nil, err
	}
	if _, ok := usageRelativePath(paths.Endpoint); ok {
		if err := appdata.EnsureUsageSubdir("."); err != nil {
			return nil, err
		}
	}
	if err := removeStaleUnixSocket(paths.Endpoint); err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: paths.Endpoint, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("listen on usage IPC socket: %w", err)
	}
	listener.SetUnlinkOnClose(false)
	if err := restrictUnixListener(listener, paths.Endpoint); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("restrict usage IPC socket: %w", err)
	}
	return listener, nil
}

func DialIPC(ctx context.Context, paths IPCPaths) (net.Conn, error) {
	if err := paths.validateEndpoint(); err != nil {
		return nil, err
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", paths.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("dial usage IPC socket: %w", err)
	}
	return connection, nil
}

func removeStaleUnixSocket(path string) error {
	parentFD, name, probePath, err := unixSocketParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	return removeStaleSocketAt(parentFD, name, probePath, probeUnixSocket)
}

func removeStaleSocketAt(parentFD int, name, path string, probe func(string) error) error {
	before, err := ownedUnixSocketAt(parentFD, name, path)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := probe(path); err != nil {
		return err
	}
	after, err := ownedUnixSocketAt(parentFD, name, path)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if !sameUnixSocketEntry(before, after) {
		return fmt.Errorf("usage IPC socket changed while probing: %s", path)
	}
	if err := unix.Unlinkat(parentFD, name, 0); err != nil {
		return fmt.Errorf("remove stale usage IPC socket: %w", err)
	}
	return unix.Fsync(parentFD)
}

func ownedUnixSocketAt(parentFD int, name, path string) (unix.Stat_t, error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(parentFD, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return stat, err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFSOCK || int(stat.Uid) != os.Geteuid() {
		return stat, fmt.Errorf("usage IPC endpoint is not an owner socket: %s", path)
	}
	return stat, nil
}

func sameUnixSocketEntry(first, second unix.Stat_t) bool {
	return first.Dev == second.Dev && first.Ino == second.Ino
}

func probeUnixSocket(path string) error {
	connection, err := net.DialTimeout("unix", path, 50*time.Millisecond)
	if err == nil {
		_ = connection.Close()
		return ErrLeaderAlreadyRunning
	}
	if errors.Is(err, unix.ECONNREFUSED) || errors.Is(err, unix.ENOENT) {
		return nil
	}
	return fmt.Errorf("probe usage IPC socket: %w", err)
}

func usageSocketLocation(path string) (int, string, bool, error) {
	relative, ok := usageRelativePath(path)
	if !ok {
		return -1, "", false, nil
	}
	if filepath.Base(relative) != relative {
		return -1, "", true, fmt.Errorf("usage IPC socket must be at usage root")
	}
	if err := appdata.EnsureUsageSubdir("."); err != nil {
		return -1, "", true, err
	}
	fd, err := unix.Open(appdata.UsageDataRootPath(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	return fd, relative, true, err
}

func unixSocketParent(path string) (int, string, string, error) {
	if rootFD, name, ok, err := usageSocketLocation(path); ok || err != nil {
		return rootFD, name, path, err
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return -1, "", "", err
	}
	parentPath, err := filepath.EvalSymlinks(filepath.Dir(absolutePath))
	if err != nil {
		return -1, "", "", err
	}
	parent, err := openAbsoluteDirectory(parentPath)
	if err != nil {
		return -1, "", "", err
	}
	parentFD, err := unix.Dup(int(parent.Fd()))
	closeErr := parent.Close()
	if err != nil {
		return -1, "", "", err
	}
	if closeErr != nil {
		unix.Close(parentFD)
		return -1, "", "", closeErr
	}
	return parentFD, filepath.Base(absolutePath), filepath.Join(parentPath, filepath.Base(absolutePath)), nil
}

func restrictUnixListener(listener *net.UnixListener, path string) error {
	file, err := listener.File()
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || info.Mode()&os.ModeSocket == 0 || int(stat.Uid) != os.Geteuid() {
		return errors.New("usage IPC listener is not an owner socket")
	}
	parentFD, name, _, err := unixSocketParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	entry, err := ownedUnixSocketAt(parentFD, name, path)
	if err != nil {
		return err
	}
	before := entry
	if err := restrictUnixSocketEntry(parentFD, name, uint64(entry.Dev), uint64(entry.Ino)); err != nil {
		return err
	}
	entry, err = ownedUnixSocketAt(parentFD, name, path)
	if err != nil {
		return err
	}
	if !sameUnixSocketEntry(before, entry) {
		return errors.New("usage IPC listener endpoint changed")
	}
	return nil
}

func readIPCToken(path string) (string, error) {
	relative, ok := usageRelativePath(path)
	if !ok {
		return "", fmt.Errorf("usage IPC token is outside secure root")
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	if err != nil {
		return "", err
	}
	defer file.Close()
	return readExactIPCToken(file)
}

func createIPCToken(path, token string) error {
	finalRelative, ok := usageRelativePath(path)
	if !ok {
		return fmt.Errorf("usage IPC token is outside secure root")
	}
	file, tempRelative, err := appdata.SecureCreateTemp(".", "ipc-token")
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = appdata.SecureRemove(tempRelative)
	}()
	if err := file.Chmod(0o600); err != nil {
		return err
	}
	if _, err := file.WriteString(token); err != nil {
		return fmt.Errorf("write usage IPC token: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync usage IPC token: %w", err)
	}
	if err := file.Close(); err != nil {
		return err
	}
	return appdata.PublishUsageAtomicNoReplace(tempRelative, finalRelative)
}

func validateUnixToken(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || !info.Mode().IsRegular() {
		return fmt.Errorf("usage IPC token is not an owner file")
	}
	return file.Chmod(0o600)
}

func openAbsoluteDirectory(path string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("directory path is not absolute")
	}
	separator := string(filepath.Separator)
	fd, err := unix.Open(separator, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	current := os.NewFile(uintptr(fd), separator)
	for _, name := range strings.Split(strings.TrimPrefix(filepath.Clean(path), separator), separator) {
		next, err := unix.Openat(int(current.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		current.Close()
		if err != nil {
			return nil, err
		}
		current = os.NewFile(uintptr(next), name)
	}
	return current, nil
}

func isNotExist(err error) bool      { return errors.Is(err, unix.ENOENT) }
func isAlreadyExists(err error) bool { return errors.Is(err, unix.EEXIST) }
