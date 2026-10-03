//go:build !windows

package appdata

import "golang.org/x/sys/unix"

// SecureUnlink removes an entry below UsageDataRootPath without pinning its inode first.
//
// SecureRemove opens its target with O_RDWR and requires a regular file so the unlink is
// tied to the inode it inspected. That is right for WAL segments, which this process owns
// and always writes itself. It is wrong for the quarantine directory: quarantine is
// deliberately visible and users are encouraged to clear it by hand, so an entry there can
// be a dangling symlink (ELOOP), a fifo or a socket (EOPNOTSUPP / "not a regular file").
// Under SecureRemove every one of those is permanently undeletable, and the caller cannot
// tell that failure apart from a real IO fault. Same lesson as SecureRemoveSocket.
//
// Confinement is unchanged: the path is still resolved part by part from the pinned usage
// root, and Unlinkat never follows the final component.
func SecureUnlink(relativePath string) error {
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
	// 目录不走这里:Unlinkat 不带 AT_REMOVEDIR 对目录一律失败,而隔离区统计本来就跳过目录。
	if err := unix.Unlinkat(parentFD, parts[len(parts)-1], 0); err != nil {
		return err
	}
	return unix.Fsync(parentFD)
}
