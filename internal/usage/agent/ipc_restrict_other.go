//go:build !windows && !darwin && !linux

package agent

import "golang.org/x/sys/unix"

func restrictUnixSocketEntry(parentFD int, name string, _, _ uint64) error {
	return unix.Fchmodat(parentFD, name, 0o600, unix.AT_SYMLINK_NOFOLLOW)
}
