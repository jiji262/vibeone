//go:build !windows

package pricing

import (
	"fmt"
	"os"
	"path/filepath"
)

func atomicReplace(temporaryPath, targetPath string) error {
	if err := os.Rename(temporaryPath, targetPath); err != nil {
		return err
	}
	if err := syncDirectory(filepath.Dir(targetPath)); err != nil {
		return fmt.Errorf("sync catalog directory: %w", err)
	}
	return nil
}

func atomicPublishNoReplace(temporaryPath, targetPath string) error {
	if err := os.Link(temporaryPath, targetPath); err != nil {
		return err
	}
	if err := os.Remove(temporaryPath); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(targetPath))
}

func syncDirectory(directory string) error {
	file, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
