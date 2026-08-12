//go:build !windows

package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const directoryOpenFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

func prepareSQLitePath(path string) error {
	if matched, err := prepareProductionSQLitePath(path); matched {
		return err
	}
	directory := filepath.Dir(path)
	directoryFD, err := openDirectoryChain(directory, true)
	if err != nil {
		return fmt.Errorf("create usage database directory: %w", err)
	}
	defer unix.Close(directoryFD)
	if directory != string(filepath.Separator) {
		if err := unix.Fchmod(directoryFD, 0o700); err != nil {
			return fmt.Errorf("secure usage database directory: %w", err)
		}
	}
	fileFD, err := unix.Openat(directoryFD, filepath.Base(path),
		unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("create usage database: %w", err)
	}
	if err := unix.Fchmod(fileFD, 0o600); err != nil {
		_ = unix.Close(fileFD)
		return fmt.Errorf("secure usage database: %w", err)
	}
	if err := unix.Close(fileFD); err != nil {
		return fmt.Errorf("close usage database: %w", err)
	}
	return nil
}

func openDirectoryChain(path string, create bool) (int, error) {
	cleaned := filepath.Clean(path)
	if !filepath.IsAbs(cleaned) {
		return -1, fmt.Errorf("usage directory is not absolute: %s", path)
	}
	current, err := unix.Open(string(filepath.Separator), directoryOpenFlags, 0)
	if err != nil {
		return -1, err
	}
	for _, component := range strings.Split(strings.TrimPrefix(cleaned, string(filepath.Separator)), string(filepath.Separator)) {
		if component == "" {
			continue
		}
		if create {
			err = unix.Mkdirat(current, component, 0o700)
			if err != nil && !errors.Is(err, unix.EEXIST) {
				_ = unix.Close(current)
				return -1, err
			}
		}
		next, openErr := unix.Openat(current, component, directoryOpenFlags, 0)
		_ = unix.Close(current)
		if openErr != nil {
			return -1, openErr
		}
		current = next
	}
	return current, nil
}

func secureSQLiteFiles(path string) error {
	if matched, err := secureProductionSQLiteFiles(path); matched {
		return err
	}
	directoryFD, err := openDirectoryChain(filepath.Dir(path), false)
	if err != nil {
		return fmt.Errorf("open usage database directory: %w", err)
	}
	defer unix.Close(directoryFD)
	base := filepath.Base(path)
	for _, name := range []string{base, base + "-wal", base + "-shm"} {
		if err := secureSQLiteFileAt(directoryFD, name); err != nil {
			return err
		}
	}
	return nil
}

func secureSQLiteFileAt(directoryFD int, name string) error {
	fileFD, err := unix.Openat(directoryFD, name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open usage database file %s: %w", name, err)
	}
	defer unix.Close(fileFD)
	if err := unix.Fchmod(fileFD, 0o600); err != nil {
		return fmt.Errorf("secure usage database file %s: %w", name, err)
	}
	return nil
}
