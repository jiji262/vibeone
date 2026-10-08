//go:build !windows

package filelock

import "os"

// lockProcessResourceCount 数本进程打开的 fd。只取名字:darwin 的 /dev/fd 用 os.ReadDir
// 会对每项 fstatat,列目录用的那个 fd 届时已关,整次读取报 EBADF,计数从来没生效过。
func lockProcessResourceCount() (int, bool) {
	for _, path := range []string{"/dev/fd", "/proc/self/fd"} {
		dir, err := os.Open(path)
		if err != nil {
			continue
		}
		names, err := dir.Readdirnames(-1)
		_ = dir.Close()
		if err == nil {
			return len(names), true
		}
	}
	return 0, false
}
