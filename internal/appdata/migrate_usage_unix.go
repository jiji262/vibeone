//go:build !windows

package appdata

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

var legacyMigrationHook = func(string, string) {}

var errAssistantNoReplaceUnsupported = errors.New("atomic assistant directory migration unsupported")

// migrateLegacyAssistantHome atomically moves one trusted directory entry inside HOME.
func migrateLegacyAssistantHome() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	homeFD, err := openNoFollowDir(home)
	if err != nil {
		return err
	}
	defer unix.Close(homeFD)
	if err := unix.Flock(homeFD, unix.LOCK_EX); err != nil {
		return err
	}
	defer unix.Flock(homeFD, unix.LOCK_UN)
	rootName, err := assistantHomeChildName(home, RootDir())
	if err != nil {
		return err
	}
	for _, legacy := range legacyRootDirs() {
		legacyName, err := assistantHomeChildName(home, legacy)
		if err != nil {
			return err
		}
		legacyMigrationHook("before-source", legacyName)
		exists, err := trustedDirectoryEntryExists(homeFD, rootName)
		if err != nil || exists {
			return err
		}
		moved, err := renameTrustedDirectoryEntry(homeFD, legacyName, rootName)
		if err != nil || moved {
			return err
		}
	}
	return nil
}

func trustedDirectoryEntryExists(homeFD int, name string) (bool, error) {
	fd, err := openDirAt(homeFD, name)
	if err == nil {
		unix.Close(fd)
		return true, nil
	}
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return false, err
}

func renameTrustedDirectoryEntry(homeFD int, source, target string) (bool, error) {
	fd, err := openDirAt(homeFD, source)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unix.Close(fd)
	var identity unix.Stat_t
	if err := unix.Fstat(fd, &identity); err != nil {
		return false, err
	}
	legacyMigrationHook("source-opened", source)
	if err := verifyTrustedDirectoryIdentity(homeFD, source, identity); err != nil {
		return false, err
	}
	legacyMigrationHook("before-rename", source)
	if err := renameAssistantDirectoryNoReplace(homeFD, source, target); err != nil {
		if errors.Is(err, unix.EEXIST) || errors.Is(err, errAssistantNoReplaceUnsupported) {
			return false, nil
		}
		if errors.Is(err, unix.ENOENT) {
			exists, targetErr := trustedDirectoryEntryExists(homeFD, target)
			if targetErr == nil && exists {
				return false, nil
			}
		}
		return false, err
	}
	if err := verifyTrustedDirectoryIdentity(homeFD, target, identity); err != nil {
		return restoreUnexpectedMigrationSource(homeFD, source, target, err)
	}
	return true, nil
}

func restoreUnexpectedMigrationSource(homeFD int, source, target string, identityErr error) (bool, error) {
	if err := renameAssistantDirectoryNoReplace(homeFD, target, source); err != nil {
		return true, fmt.Errorf("%w; restore unexpected source: %v", identityErr, err)
	}
	return false, identityErr
}

func verifyTrustedDirectoryIdentity(homeFD int, name string, expected unix.Stat_t) error {
	var current unix.Stat_t
	if err := unix.Fstatat(homeFD, name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if current.Mode&unix.S_IFMT != unix.S_IFDIR || current.Dev != expected.Dev || current.Ino != expected.Ino {
		return fmt.Errorf("assistant directory changed during migration: %s", name)
	}
	return nil
}

func assistantHomeChildName(home, path string) (string, error) {
	relative, err := filepath.Rel(home, path)
	if err != nil || relative == "." || filepath.IsAbs(relative) || filepath.Dir(relative) != "." {
		return "", fmt.Errorf("assistant path escapes home: %s", path)
	}
	return relative, nil
}
