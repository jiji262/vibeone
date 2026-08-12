//go:build !windows

package runtime

import (
	"fmt"
	"math"

	"golang.org/x/sys/unix"
)

func platformDiskFreeBytes(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	blockSize, available := uint64(stat.Bsize), uint64(stat.Bavail)
	if blockSize == 0 {
		return 0, fmt.Errorf("statfs returned zero block size")
	}
	if available > math.MaxUint64/blockSize {
		return 0, fmt.Errorf("statfs available byte count overflows")
	}
	return available * blockSize, nil
}
