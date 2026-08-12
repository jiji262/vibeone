package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
)

func prepareProductionSQLitePath(path string) (bool, error) {
	if !isProductionSQLitePath(path) {
		return false, nil
	}
	if err := appdata.EnsureUsageSubdir("."); err != nil {
		return true, err
	}
	file, err := appdata.SecureOpenFile(filepath.Base(appdata.UsageDatabasePath()),
		os.O_RDWR|os.O_CREATE, appdata.UsageFileMode())
	if err != nil {
		return true, err
	}
	if err := file.Close(); err != nil {
		return true, err
	}
	return true, appdata.EnsureUsageFilePermissions(appdata.UsageDatabasePath())
}

func secureProductionSQLiteFiles(path string) (bool, error) {
	if !isProductionSQLitePath(path) {
		return false, nil
	}
	paths := []string{
		appdata.UsageDatabasePath(), appdata.UsageDatabaseWALPath(), appdata.UsageDatabaseSHMPath(),
	}
	for _, absolute := range paths {
		file, err := appdata.SecureOpenFile(filepath.Base(absolute), os.O_RDWR, 0)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return true, err
		}
		if err := file.Close(); err != nil {
			return true, err
		}
		if err := appdata.EnsureUsageFilePermissions(absolute); err != nil {
			return true, fmt.Errorf("secure usage database file %s: %w", filepath.Base(absolute), err)
		}
	}
	return true, nil
}

func isProductionSQLitePath(path string) bool {
	expected := canonicalDatabasePath(appdata.UsageDatabasePath())
	return filepath.Clean(path) == filepath.Clean(expected)
}
