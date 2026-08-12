//go:build !windows

package appdata

import (
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// SecureWalk walks a directory tree without descending through symbolic links.
func SecureWalk(relativeDir string, visit fs.WalkDirFunc) error {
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
	dir := os.NewFile(uintptr(dirFD), filepath.Join(UsageDataRootPath(), relativeDir))
	err = walkUsageDir(dir, visit)
	if err == fs.SkipAll {
		return nil
	}
	return err
}

func walkUsageDir(dir *os.File, visit fs.WalkDirFunc) error {
	defer dir.Close()
	path := dir.Name()
	info, err := dir.Stat()
	if err != nil {
		return visit(path, nil, err)
	}
	if err := visit(path, fs.FileInfoToDirEntry(info), nil); err != nil {
		if err == fs.SkipDir {
			return nil
		}
		return err
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return visit(path, fs.FileInfoToDirEntry(info), err)
	}
	for _, entry := range entries {
		childPath := filepath.Join(path, entry.Name())
		if !entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			if err := visit(childPath, entry, nil); err == fs.SkipDir {
				return nil
			} else if err != nil {
				return err
			}
			continue
		}
		childFD, err := unix.Openat(int(dir.Fd()), entry.Name(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		if err := walkUsageDir(os.NewFile(uintptr(childFD), childPath), visit); err != nil {
			return err
		}
	}
	return nil
}
