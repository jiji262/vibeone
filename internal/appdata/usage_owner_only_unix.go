//go:build !windows

package appdata

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// OpenUsageFileOwnerOnly opens and validates an existing regular usage file.
func OpenUsageFileOwnerOnly(relativePath string) (*os.File, error) {
	file, err := SecureOpenFile(relativePath, os.O_RDONLY, UsageFileMode())
	if err != nil {
		return nil, err
	}
	if err := ValidateUsageFileOwnerOnly(file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// ValidateUsageFileOwnerOnly verifies an already-open usage file without repairing it.
func ValidateUsageFileOwnerOnly(file *os.File) error {
	if file == nil {
		return fmt.Errorf("usage file is required")
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return err
	}
	return validateUsageOwnerOnlyStat(stat, unix.S_IFREG, uint32(UsageFileMode()))
}

// ValidateUsageDirectoryOwnerOnly verifies a no-follow usage directory.
func ValidateUsageDirectoryOwnerOnly(relativeDir string) error {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return err
	}
	rootFD, err := openUsageRoot()
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	dirFD, err := openRelativeDir(rootFD, parts)
	if err != nil {
		return err
	}
	defer unix.Close(dirFD)
	var stat unix.Stat_t
	if err := unix.Fstat(dirFD, &stat); err != nil {
		return err
	}
	return validateUsageOwnerOnlyStat(stat, unix.S_IFDIR, 0o700)
}

func validateUsageOwnerOnlyStat(stat unix.Stat_t, kind, mode uint32) error {
	actualMode := uint32(stat.Mode)
	if actualMode&unix.S_IFMT != kind {
		return fmt.Errorf("usage path has unexpected file type")
	}
	if stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("usage path is not owned by current user")
	}
	if actualMode&0o777 != mode {
		return fmt.Errorf("usage path permissions are not owner-only")
	}
	return nil
}
