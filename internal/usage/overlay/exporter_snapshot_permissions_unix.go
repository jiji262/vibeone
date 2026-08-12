//go:build !windows

package overlay

import (
	"fmt"
	"os"
	"syscall"
)

// ValidateOriginalExporterFileOwnerOnly rejects group/other access and files
// not owned by the current effective user.
func ValidateOriginalExporterFileOwnerOnly(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("original exporter TLS material is not owner-only")
	}
	return nil
}

// ValidateOriginalExporterFilePublic permits public reads but rejects
// untrusted ownership and group/other writes.
func ValidateOriginalExporterFilePublic(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	trustedOwner := ok && (stat.Uid == uint32(os.Geteuid()) || stat.Uid == 0)
	if !trustedOwner || info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("original exporter TLS material is publicly writable")
	}
	return nil
}
