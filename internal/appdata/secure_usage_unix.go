//go:build !windows

package appdata

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// EnsureUsageSubdir creates an owner-only directory below UsageDataRootPath.
func EnsureUsageSubdir(relativeDir string) error {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return err
	}
	rootFD, err := openOrCreateUsageRoot()
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	return ensureDirsAt(rootFD, parts)
}

// SecureOpenFile opens a regular file beneath UsageDataRootPath without links.
func SecureOpenFile(relativePath string, flag int, perm os.FileMode) (*os.File, error) {
	parentFD, name, err := secureUsageParent(relativePath)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parentFD)
	mode := uint32(perm.Perm() & UsageFileMode())
	fd, err := unix.Openat(parentFD, name, flag|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	if err != nil {
		return nil, err
	}
	if err := verifyRegularFD(fd); err != nil {
		unix.Close(fd)
		return nil, err
	}
	if flag&os.O_CREATE != 0 {
		if err := unix.Fchmod(fd, mode); err != nil {
			unix.Close(fd)
			return nil, err
		}
	}
	return os.NewFile(uintptr(fd), filepath.Base(relativePath)), nil
}

// SecureCreateTemp creates an exclusive owner-only file below a usage subdirectory.
func SecureCreateTemp(relativeDir, pattern string) (*os.File, string, error) {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return nil, "", err
	}
	if err := EnsureUsageSubdir(relativeDir); err != nil {
		return nil, "", err
	}
	rootFD, err := openUsageRoot()
	if err != nil {
		return nil, "", err
	}
	defer unix.Close(rootFD)
	dirFD, err := openRelativeDir(rootFD, parts)
	if err != nil {
		return nil, "", err
	}
	defer unix.Close(dirFD)
	for range 32 {
		name, err := secureTempName(pattern)
		if err != nil {
			return nil, "", err
		}
		fd, err := unix.Openat(dirFD, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(UsageFileMode()))
		if err == unix.EEXIST {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		return os.NewFile(uintptr(fd), name), filepath.Join(relativeDir, name), nil
	}
	return nil, "", fmt.Errorf("create secure usage temp: exhausted names")
}

// SecureReadDir lists a directory below UsageDataRootPath without following links.
func SecureReadDir(relativeDir string) ([]os.DirEntry, error) {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return nil, err
	}
	rootFD, err := openUsageRoot()
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootFD)
	dirFD, err := openRelativeDir(rootFD, parts)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(dirFD), relativeDir)
	entries, err := dir.ReadDir(-1)
	closeErr := dir.Close()
	if err != nil {
		return nil, err
	}
	return entries, closeErr
}

// SyncUsageDirectory fsyncs a directory beneath UsageDataRootPath.
func SyncUsageDirectory(relativeDir string) error {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return err
	}
	rootFD, err := openUsageRoot()
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	dirFD, err := openRelativeDir(rootFD, parts)
	if err != nil {
		return err
	}
	defer unix.Close(dirFD)
	return unix.Fsync(dirFD)
}

func secureUsageParent(relativePath string) (int, string, error) {
	parts, err := secureUsageParts(relativePath, false)
	if err != nil {
		return -1, "", err
	}
	rootFD, err := openUsageRoot()
	if err != nil {
		return -1, "", err
	}
	parentFD, err := openRelativeDir(rootFD, parts[:len(parts)-1])
	unix.Close(rootFD)
	if err != nil {
		return -1, "", err
	}
	return parentFD, parts[len(parts)-1], nil
}

func secureUsageParts(path string, allowRoot bool) ([]string, error) {
	if filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("usage path must be a clean relative descendant: %q", path)
	}
	if path == "." && allowRoot {
		return nil, nil
	}
	if path == "" || path == "." || strings.HasPrefix(path, ".."+string(filepath.Separator)) || path == ".." {
		return nil, fmt.Errorf("invalid usage path %q", path)
	}
	return strings.Split(path, string(filepath.Separator)), nil
}

func secureTempName(pattern string) (string, error) {
	if strings.ContainsAny(pattern, `/\\`) || pattern == "" {
		return "", fmt.Errorf("invalid usage temp pattern %q", pattern)
	}
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%x", pattern, bytes), nil
}

func verifyRegularFD(fd int) error {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("usage path is not a regular file")
	}
	return nil
}
