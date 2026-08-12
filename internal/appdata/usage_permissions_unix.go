//go:build !windows

package appdata

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func ensureUsageDirectory(path string) error {
	rootFD, err := openUsageDataRoot()
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	parts, err := relativeUsageParts(DataRootPath(), path)
	if err != nil {
		return err
	}
	return ensureDirsAt(rootFD, parts)
}

func EnsureUsageFilePermissions(path string) error {
	usageFD, err := openUsageRoot()
	if err != nil {
		return err
	}
	defer unix.Close(usageFD)
	parts, err := relativeUsageParts(UsageDataRootPath(), path)
	if err != nil || len(parts) == 0 {
		return fmt.Errorf("invalid usage file path %q", path)
	}
	parentFD, err := openRelativeDir(usageFD, parts[:len(parts)-1])
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	fileFD, err := unix.Openat(parentFD, parts[len(parts)-1], unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fileFD)
	var stat unix.Stat_t
	if err := unix.Fstat(fileFD, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("usage path is not a regular file: %s", path)
	}
	return unix.Fchmod(fileFD, uint32(UsageFileMode()))
}

func openUsageDataRoot() (int, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return -1, err
	}
	homeFD, err := openNoFollowDir(home)
	if err != nil {
		return -1, err
	}
	defer unix.Close(homeFD)
	parts, err := relativeUsageParts(home, DataRootPath())
	if err != nil {
		return -1, err
	}
	return openRelativeDir(homeFD, parts)
}

func openUsageRoot() (int, error) {
	dataFD, err := openUsageDataRoot()
	if err != nil {
		return -1, err
	}
	defer unix.Close(dataFD)
	return openDirAt(dataFD, "usage")
}

func openNoFollowDir(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		return -1, fmt.Errorf("usage path is not a directory: %s", path)
	}
	return fd, nil
}

func ensureDirsAt(parentFD int, parts []string) (err error) {
	currentFD := parentFD
	defer func() {
		if currentFD != parentFD {
			_ = unix.Close(currentFD)
		}
	}()
	for _, part := range parts {
		if err = unix.Mkdirat(currentFD, part, 0o700); err != nil && err != unix.EEXIST {
			return err
		}
		var nextFD int
		nextFD, err = openDirAt(currentFD, part)
		if err != nil {
			return err
		}
		if currentFD != parentFD {
			_ = unix.Close(currentFD)
		}
		currentFD = nextFD
		if err = unix.Fchmod(currentFD, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func openRelativeDir(parentFD int, parts []string) (int, error) {
	currentFD := parentFD
	for _, part := range parts {
		nextFD, err := openDirAt(currentFD, part)
		if currentFD != parentFD {
			_ = unix.Close(currentFD)
		}
		if err != nil {
			return -1, err
		}
		currentFD = nextFD
	}
	if currentFD == parentFD {
		return unix.Dup(parentFD)
	}
	return currentFD, nil
}

func openDirAt(parentFD int, name string) (int, error) {
	return unix.Openat(parentFD, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}

func relativeUsageParts(root, target string) ([]string, error) {
	relative, err := filepath.Rel(root, target)
	if err != nil || relative == "." || filepath.IsAbs(relative) {
		return nil, fmt.Errorf("invalid usage path %q", target)
	}
	parts := strings.Split(relative, string(filepath.Separator))
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("invalid usage path %q", target)
		}
	}
	return parts, nil
}
