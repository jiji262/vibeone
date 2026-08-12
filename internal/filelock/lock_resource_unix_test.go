//go:build !windows

package filelock

import "os"

func lockProcessResourceCount() (int, bool) {
	for _, path := range []string{"/dev/fd", "/proc/self/fd"} {
		entries, err := os.ReadDir(path)
		if err == nil {
			return len(entries), true
		}
	}
	return 0, false
}
