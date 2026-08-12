//go:build !windows

package otel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

type rawBodyRoot struct {
	file *os.File
	path string
	info os.FileInfo
}

func openRawBodyRoot(path string) (*rawBodyRoot, error) {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return nil, fmt.Errorf("raw body root must be absolute")
	}
	fd, err := unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, component := range strings.Split(strings.TrimPrefix(clean, string(filepath.Separator)), string(filepath.Separator)) {
		if component == "" {
			continue
		}
		next, openErr := openDirectoryAt(fd, component)
		unix.Close(fd)
		if openErr != nil {
			return nil, openErr
		}
		fd = next
	}
	file := os.NewFile(uintptr(fd), clean)
	info, err := file.Stat()
	if err != nil || !info.IsDir() {
		file.Close()
		if err == nil {
			err = errRawBodyNotRegular
		}
		return nil, err
	}
	return &rawBodyRoot{file: file, path: clean, info: info}, nil
}
func openDirectoryAt(parent int, name string) (int, error) {
	if err := validateRawBodyEntryAt(parent, name, unix.S_IFDIR); err != nil {
		return -1, err
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if errors.Is(err, unix.ELOOP) {
		return -1, errRawBodySymlink
	}
	return fd, err
}
func validateRawBodyEntryAt(parent int, name string, expected uint32) error {
	var stat unix.Stat_t
	if err := unix.Fstatat(parent, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	mode := uint32(stat.Mode) & unix.S_IFMT
	if mode == unix.S_IFLNK {
		return errRawBodySymlink
	}
	if mode != expected {
		return errRawBodyNotRegular
	}
	return nil
}
func (root *rawBodyRoot) Close() error { return root.file.Close() }
func (root *rawBodyRoot) ReadDir() ([]os.DirEntry, error) {
	fd, err := unix.Dup(int(root.file.Fd()))
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), root.path)
	defer file.Close()
	entries, err := file.ReadDir(-1)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, err
}
func (root *rawBodyRoot) OpenRegular(name string) (*os.File, os.FileInfo, error) {
	if name == "" || name != filepath.Base(name) {
		return nil, nil, errRawBodyNotRegular
	}
	if err := validateRawBodyEntryAt(int(root.file.Fd()), name, unix.S_IFREG); err != nil {
		return nil, nil, err
	}
	fd, err := unix.Openat(int(root.file.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ELOOP) {
		return nil, nil, errRawBodySymlink
	}
	if err != nil {
		return nil, nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err == nil {
			err = errRawBodyNotRegular
		}
		return nil, nil, err
	}
	return file, info, nil
}
func (root *rawBodyRoot) Revalidate() error {
	current, err := openRawBodyRoot(root.path)
	if err != nil {
		return err
	}
	defer current.Close()
	if !os.SameFile(root.info, current.info) {
		return errRawBodyChanged
	}
	return nil
}

func rawBodyFileIdentity(file *os.File) (string, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return "", err
	}
	return hashRawBodyIdentity(fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)), nil
}
