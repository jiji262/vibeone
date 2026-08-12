//go:build !windows

package appdata

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func ensureAssistantLayout() error {
	rootFD, err := openOrCreateAssistantRoot()
	if err != nil {
		return fmt.Errorf("create assistant home: %w", err)
	}
	defer unix.Close(rootFD)
	for _, name := range []string{"data", "history", "rules", "logs"} {
		fd, err := openOrCreateDirsNoChmod(rootFD, []string{name})
		if err != nil {
			return fmt.Errorf("create assistant directory %s: %w", name, err)
		}
		unix.Close(fd)
	}
	return ensureUsageLayoutAt(rootFD)
}

func openOrCreateAssistantRoot() (int, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return -1, err
	}
	homeFD, err := openNoFollowDir(home)
	if err != nil {
		return -1, err
	}
	defer unix.Close(homeFD)
	parts, err := relativeUsageParts(home, RootDir())
	if err != nil {
		return -1, err
	}
	return openOrCreateDirsNoChmod(homeFD, parts)
}

func ensureUsageLayoutAt(rootFD int) error {
	dataFD, err := openDirAt(rootFD, "data")
	if err != nil {
		return err
	}
	defer unix.Close(dataFD)
	if err := ensureDirsAt(dataFD, []string{"usage"}); err != nil {
		return err
	}
	usageFD, err := openDirAt(dataFD, "usage")
	if err != nil {
		return err
	}
	defer unix.Close(usageFD)
	for _, path := range usageLayoutDirectories() {
		if err := ensureDirsAt(usageFD, []string{filepath.Base(path)}); err != nil {
			return fmt.Errorf("create usage directory %s: %w", path, err)
		}
	}
	return nil
}

func openOrCreateUsageRoot() (int, error) {
	rootFD, err := openOrCreateAssistantRoot()
	if err != nil {
		return -1, err
	}
	defer unix.Close(rootFD)
	dataFD, err := openOrCreateDirsNoChmod(rootFD, []string{"data"})
	if err != nil {
		return -1, err
	}
	defer unix.Close(dataFD)
	if err := ensureDirsAt(dataFD, []string{"usage"}); err != nil {
		return -1, err
	}
	return openDirAt(dataFD, "usage")
}

func openOrCreateDirsNoChmod(parentFD int, parts []string) (int, error) {
	currentFD := parentFD
	for _, part := range parts {
		if err := unix.Mkdirat(currentFD, part, 0o755); err != nil && err != unix.EEXIST {
			if currentFD != parentFD {
				unix.Close(currentFD)
			}
			return -1, err
		}
		nextFD, err := openDirAt(currentFD, part)
		if currentFD != parentFD {
			unix.Close(currentFD)
		}
		if err != nil {
			return -1, err
		}
		currentFD = nextFD
	}
	if currentFD == parentFD {
		return unix.Dup(parentFD)
	}
	return currentFD, nil
}
