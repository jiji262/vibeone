package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
)

func removeUsageRuntimePath(path string) error {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	if err != nil || !safeUsageRelative(relative) {
		return fmt.Errorf("runtime path is outside usage root: %q", path)
	}
	err = removeUsageRuntimeEntry(path, relative)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove usage runtime path %q: %w", relative, err)
	}
	return nil
}

// The live IPC endpoint is a socket. SecureRemove pins its target with O_RDWR
// before unlinking, which fails on a socket with EOPNOTSUPP and used to abort
// the whole uninstall, roll the registration back, and re-register the agent.
func removeUsageRuntimeEntry(path, relative string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket != 0 {
		return appdata.SecureRemoveSocket(relative)
	}
	return appdata.SecureRemove(relative)
}
