package pricing

import (
	"fmt"
	"os"
	"path/filepath"
)

type replaceFunc func(temporaryPath, targetPath string) error

func writeCatalogAtomic(path string, payload []byte) error {
	return writeCatalogAtomicWithReplace(path, payload, atomicReplace)
}

func writeCatalogAtomicNoReplace(path string, payload []byte) error {
	return writeCatalogAtomicWithReplace(path, payload, atomicPublishNoReplace)
}

func writeCatalogAtomicWithSync(path string, payload []byte, syncFn func(string) error) error {
	replace := func(temporaryPath, targetPath string) error {
		if err := os.Rename(temporaryPath, targetPath); err != nil {
			return err
		}
		if err := syncFn(filepath.Dir(targetPath)); err != nil {
			return fmt.Errorf("sync catalog directory: %w", err)
		}
		return nil
	}
	return writeCatalogAtomicWithReplace(path, payload, replace)
}

func writeCatalogAtomicWithReplace(path string, payload []byte, replace replaceFunc) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create catalog directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".price-catalog-*")
	if err != nil {
		return fmt.Errorf("create temporary catalog: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := writeAndSync(temporary, payload); err != nil {
		return err
	}
	if err := replace(temporaryPath, path); err != nil {
		return fmt.Errorf("install price catalog: %w", err)
	}
	return nil
}

func writeAndSync(file *os.File, payload []byte) error {
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("secure temporary catalog: %w", err)
	}
	if _, err := file.Write(payload); err != nil {
		file.Close()
		return fmt.Errorf("write temporary catalog: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("sync temporary catalog: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close temporary catalog: %w", err)
	}
	return nil
}
