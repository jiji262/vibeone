//go:build !windows

package claude

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type openedKind int

const (
	openedDirectory openedKind = iota
	openedRegular
)

func openRoot(path string) (*os.File, error) {
	return openAbsolute(path, openedDirectory)
}

func openVerified(path string) (*os.File, error) {
	return openAbsolute(path, openedRegular)
}

func openDirectoryAt(parent *os.File, name string) (*os.File, error) {
	return openAt(parent, name, openedDirectory)
}

func openRegularAt(parent *os.File, name string) (*os.File, error) {
	return openAt(parent, name, openedRegular)
}

func openAbsolute(path string, kind openedKind) (*os.File, error) {
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	native := nativeAbsolute(absolute)
	rootFD, err := unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	current := os.NewFile(uintptr(rootFD), string(filepath.Separator))
	parts := pathParts(native)
	for index, part := range parts {
		nextKind := openedDirectory
		if index == len(parts)-1 {
			nextKind = kind
		}
		next, err := openAt(current, part, nextKind)
		_ = current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return relabelOpened(current, absolute)
}

func openAt(parent *os.File, name string, kind openedKind) (*os.File, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, filepath.Separator) {
		return nil, errUnsafeFile
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if kind == openedDirectory {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(int(parent.Fd()), name, flags, 0)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
		return nil, errUnsafeFile
	}
	if err != nil {
		return nil, err
	}
	return wrapOpened(fd, filepath.Join(parent.Name(), name), kind)
}

func wrapOpened(fd int, path string, kind openedKind) (*os.File, error) {
	file := os.NewFile(uintptr(fd), path)
	if file == nil {
		_ = unix.Close(fd)
		return nil, errors.New("wrap Claude file descriptor")
	}
	info, err := file.Stat()
	wantDirectory := kind == openedDirectory
	if err != nil || info.IsDir() != wantDirectory || (!wantDirectory && !info.Mode().IsRegular()) {
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		return nil, errUnsafeFile
	}
	return file, nil
}

func nativeAbsolute(path string) string {
	if runtime.GOOS == "darwin" && strings.HasPrefix(path, "/var/") {
		return "/private" + path
	}
	return path
}

func pathParts(path string) []string {
	relative := strings.TrimPrefix(path, string(filepath.Separator))
	if relative == "" {
		return nil
	}
	return strings.Split(relative, string(filepath.Separator))
}

func relabelOpened(file *os.File, path string) (*os.File, error) {
	fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	_ = file.Close()
	if err != nil {
		return nil, err
	}
	relabeled := os.NewFile(uintptr(fd), path)
	if relabeled == nil {
		_ = unix.Close(fd)
		return nil, errors.New("relabel Claude file descriptor")
	}
	return relabeled, nil
}

func openedFileIdentity(file *os.File) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("Claude file identity unavailable")
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}
