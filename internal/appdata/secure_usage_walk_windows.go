//go:build windows

package appdata

import (
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// SecureWalk walks a directory tree without descending through symbolic links.
func SecureWalk(relativeDir string, visit fs.WalkDirFunc) error {
	path, err := secureUsageWindowsPath(relativeDir, true)
	if err != nil {
		return err
	}
	handle, err := secureUsageDirectoryHandle(relativeDir)
	if err != nil {
		return err
	}
	err = walkUsageWindowsDir(os.NewFile(uintptr(handle), path), visit)
	if err == fs.SkipAll {
		return nil
	}
	return err
}

func walkUsageWindowsDir(dir *os.File, visit fs.WalkDirFunc) error {
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return visit(dir.Name(), nil, err)
	}
	if err := visit(dir.Name(), fs.FileInfoToDirEntry(info), nil); err != nil {
		if err == fs.SkipDir {
			return nil
		}
		return err
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return visit(dir.Name(), fs.FileInfoToDirEntry(info), err)
	}
	for _, entry := range entries {
		path := filepath.Join(dir.Name(), entry.Name())
		if !entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			if err := visit(path, entry, nil); err == fs.SkipDir {
				return nil
			} else if err != nil {
				return err
			}
			continue
		}
		handle, err := ntOpenUsageDirectory(windows.Handle(dir.Fd()), entry.Name(), false)
		if err != nil {
			return err
		}
		if err := walkUsageWindowsDir(os.NewFile(uintptr(handle), path), visit); err != nil {
			return err
		}
	}
	return nil
}
