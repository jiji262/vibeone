package agent

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func restrictUnixSocketEntry(parentFD int, name string, expectedDev, expectedIno uint64) error {
	fd, err := unix.Openat(parentFD, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFSOCK || uint64(stat.Dev) != expectedDev || uint64(stat.Ino) != expectedIno {
		return fmt.Errorf("usage IPC listener endpoint changed")
	}
	return unix.Fchmodat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd), 0o600, 0)
}
