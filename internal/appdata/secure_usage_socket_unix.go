//go:build !windows

package appdata

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// SecureRemoveSocket unlinks an owner-only unix socket below UsageDataRootPath.
// SecureRemove cannot be reused because it opens its target with O_RDWR to pin
// the inode, and opening a socket fails with EOPNOTSUPP. Identity is verified
// with Fstatat(AT_SYMLINK_NOFOLLOW) against a pinned parent directory instead.
func SecureRemoveSocket(relativePath string) error {
	parts, err := secureUsageParts(relativePath, false)
	if err != nil {
		return err
	}
	rootFD, err := openUsageRoot()
	if err != nil {
		return err
	}
	if err := unix.Flock(rootFD, unix.LOCK_EX); err != nil {
		unix.Close(rootFD)
		return err
	}
	defer unlockUsageRoot(rootFD)
	parentFD, err := openRelativeDir(rootFD, parts[:len(parts)-1])
	if err != nil {
		return err
	}
	defer unix.Close(parentFD)
	return unlinkOwnerSocketAt(parentFD, parts[len(parts)-1])
}

func unlinkOwnerSocketAt(parentFD int, name string) error {
	var stat unix.Stat_t
	if err := unix.Fstatat(parentFD, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFSOCK || int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("usage path is not an owner socket: %s", name)
	}
	if err := unix.Unlinkat(parentFD, name, 0); err != nil {
		return err
	}
	return unix.Fsync(parentFD)
}
