//go:build !windows

package appdata

import (
	"fmt"

	"golang.org/x/sys/unix"
)

var usageMutationHook = func(string) {}

type usageMutationSource struct {
	rootFD   int
	parentFD int
	fileFD   int
	name     string
	stat     unix.Stat_t
}

func (source *usageMutationSource) close() {
	_ = unix.Close(source.fileFD)
	_ = unix.Close(source.parentFD)
	_ = unix.Flock(source.rootFD, unix.LOCK_UN)
	_ = unix.Close(source.rootFD)
}

func openUsageMutationSource(relativePath string) (*usageMutationSource, error) {
	parts, err := secureUsageParts(relativePath, false)
	if err != nil {
		return nil, err
	}
	rootFD, err := openUsageRoot()
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(rootFD, unix.LOCK_EX); err != nil {
		unix.Close(rootFD)
		return nil, err
	}
	parentFD, err := openRelativeDir(rootFD, parts[:len(parts)-1])
	if err != nil {
		unlockUsageRoot(rootFD)
		return nil, err
	}
	fileFD, stat, err := openRegularAt(parentFD, parts[len(parts)-1])
	if err != nil {
		unix.Close(parentFD)
		unlockUsageRoot(rootFD)
		return nil, err
	}
	return &usageMutationSource{rootFD: rootFD, parentFD: parentFD, fileFD: fileFD, name: parts[len(parts)-1], stat: stat}, nil
}

func openRegularAt(parentFD int, name string) (int, unix.Stat_t, error) {
	fd, err := unix.Openat(parentFD, name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, unix.Stat_t{}, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		if err != nil {
			return -1, stat, err
		}
		return -1, stat, fmt.Errorf("usage path is not a regular file")
	}
	return fd, stat, nil
}

func unlockUsageRoot(rootFD int) {
	_ = unix.Flock(rootFD, unix.LOCK_UN)
	_ = unix.Close(rootFD)
}

func (source *usageMutationSource) verifyName() error {
	var current unix.Stat_t
	if err := unix.Fstatat(source.parentFD, source.name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if current.Mode&unix.S_IFMT != unix.S_IFREG || current.Dev != source.stat.Dev || current.Ino != source.stat.Ino {
		return fmt.Errorf("usage source changed during mutation: %s", source.name)
	}
	return nil
}

// FinalizeUsageAtomic renames a held temp file and persists both parent directories.
func FinalizeUsageAtomic(tempRelative, finalRelative string) error {
	source, err := openUsageMutationSource(tempRelative)
	if err != nil {
		return err
	}
	defer source.close()
	toFD, finalName, err := openUsageMutationTarget(source.rootFD, finalRelative)
	if err != nil {
		return err
	}
	defer unix.Close(toFD)
	if err := unix.Fsync(source.fileFD); err != nil {
		return err
	}
	usageMutationHook("finalize")
	if err := source.verifyName(); err != nil {
		return err
	}
	if err := unix.Renameat(source.parentFD, source.name, toFD, finalName); err != nil {
		return err
	}
	if err := verifyTargetIdentity(toFD, finalName, source.stat); err != nil {
		cleanupUsageTarget(toFD, finalName)
		return err
	}
	return syncUsageMutationDirs(source.parentFD, toFD)
}

// PublishUsageAtomicNoReplace publishes a held temp inode only when the target is absent.
func PublishUsageAtomicNoReplace(tempRelative, finalRelative string) error {
	source, err := openUsageMutationSource(tempRelative)
	if err != nil {
		return err
	}
	defer source.close()
	toFD, finalName, err := openUsageMutationTarget(source.rootFD, finalRelative)
	if err != nil {
		return err
	}
	defer unix.Close(toFD)
	if err := unix.Fsync(source.fileFD); err != nil {
		return err
	}
	usageMutationHook("publish")
	if err := source.verifyName(); err != nil {
		return err
	}
	if err := unix.Linkat(source.parentFD, source.name, toFD, finalName, 0); err != nil {
		return err
	}
	return finishUsagePublish(source, toFD, finalName)
}

func finishUsagePublish(source *usageMutationSource, toFD int, finalName string) error {
	if err := verifyTargetIdentity(toFD, finalName, source.stat); err != nil {
		cleanupUsageTarget(toFD, finalName)
		return err
	}
	if err := unix.Fsync(toFD); err != nil {
		cleanupUsageTarget(toFD, finalName)
		return err
	}
	if err := source.verifyName(); err != nil {
		cleanupUsageTarget(toFD, finalName)
		return err
	}
	if err := unix.Unlinkat(source.parentFD, source.name, 0); err != nil {
		cleanupUsageTarget(toFD, finalName)
		return err
	}
	return unix.Fsync(source.parentFD)
}

func cleanupUsageTarget(parentFD int, name string) {
	_ = unix.Unlinkat(parentFD, name, 0)
	_ = unix.Fsync(parentFD)
}

// SecureRemove removes the same regular inode that was verified and held open.
func SecureRemove(relativePath string) error {
	source, err := openUsageMutationSource(relativePath)
	if err != nil {
		return err
	}
	defer source.close()
	usageMutationHook("remove")
	if err := source.verifyName(); err != nil {
		return err
	}
	if err := unix.Unlinkat(source.parentFD, source.name, 0); err != nil {
		return err
	}
	return unix.Fsync(source.parentFD)
}

func openUsageMutationTarget(rootFD int, relativePath string) (int, string, error) {
	parts, err := secureUsageParts(relativePath, false)
	if err != nil {
		return -1, "", err
	}
	fd, err := openRelativeDir(rootFD, parts[:len(parts)-1])
	if err != nil {
		return -1, "", err
	}
	return fd, parts[len(parts)-1], nil
}

func verifyTargetIdentity(parentFD int, name string, expected unix.Stat_t) error {
	var current unix.Stat_t
	if err := unix.Fstatat(parentFD, name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if current.Mode&unix.S_IFMT != unix.S_IFREG || current.Dev != expected.Dev || current.Ino != expected.Ino {
		return fmt.Errorf("usage target changed during mutation: %s", name)
	}
	return nil
}

func syncUsageMutationDirs(sourceFD, targetFD int) error {
	if err := unix.Fsync(sourceFD); err != nil {
		return err
	}
	return unix.Fsync(targetFD)
}
