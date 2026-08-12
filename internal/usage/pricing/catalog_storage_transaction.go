package pricing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

type catalogCandidate struct {
	payload []byte
	catalog Catalog
}

type catalogInstallDecision uint8

const (
	catalogInstallUnchanged catalogInstallDecision = iota
	catalogInstallNoReplace
	catalogInstallReplace
)

type catalogTransactionBackend interface {
	Read(limit int64) ([]byte, bool, error)
	acquire(context.Context) (*filelock.Lock, error)
	publish(payload []byte, replace bool) error
}

const catalogLockOpenAttempts = 3

func (storage secureCatalogStorage) Install(ctx context.Context, candidate catalogCandidate) (bool, error) {
	return installCatalogTransaction(ctx, storage, candidate)
}

func (storage plainCatalogStorage) Install(ctx context.Context, candidate catalogCandidate) (bool, error) {
	return installCatalogTransaction(ctx, storage, candidate)
}

func installCatalogTransaction(
	ctx context.Context, storage catalogTransactionBackend, candidate catalogCandidate,
) (installed bool, err error) {
	lock, err := storage.acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("lock price catalog: %w", err)
	}
	defer func() { err = errors.Join(err, lock.Release()) }()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	decision, err := shouldInstallCatalog(storage, candidate)
	if err != nil || decision == catalogInstallUnchanged {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := storage.publish(candidate.payload, decision == catalogInstallReplace); err != nil {
		return false, err
	}
	return true, nil
}

func (secureCatalogStorage) acquire(ctx context.Context) (*filelock.Lock, error) {
	relative, err := catalogUsageRelative(appdata.UsagePriceCatalogLockPath())
	if err != nil {
		return nil, err
	}
	file, err := openSecureCatalogLock(ctx, relative)
	if err != nil {
		return nil, fmt.Errorf("securely open price catalog lock: %w", err)
	}
	return acquireCatalogFileLock(ctx, file)
}

func openSecureCatalogLock(ctx context.Context, relative string) (*os.File, error) {
	var openErr error
	for range catalogLockOpenAttempts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := appdata.EnsureUsageSubdir("."); err != nil {
			return nil, fmt.Errorf("prepare price catalog lock directory: %w", err)
		}
		file, err := appdata.SecureOpenFile(relative, os.O_CREATE|os.O_RDWR, appdata.UsageFileMode())
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return file, err
		}
		openErr = err
	}
	return nil, openErr
}

func (storage plainCatalogStorage) acquire(ctx context.Context) (*filelock.Lock, error) {
	if err := os.MkdirAll(filepath.Dir(storage.path), 0o700); err != nil {
		return nil, fmt.Errorf("create test catalog directory: %w", err)
	}
	file, err := os.OpenFile(storage.path+".lock", os.O_CREATE|os.O_RDWR, appdata.UsageFileMode())
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(appdata.UsageFileMode()); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return acquireCatalogFileLock(ctx, file)
}

func acquireCatalogFileLock(ctx context.Context, file *os.File) (*filelock.Lock, error) {
	lock, acquireErr := filelock.AcquireFileContext(ctx, file)
	closeErr := file.Close()
	if acquireErr != nil {
		return nil, errors.Join(acquireErr, closeErr)
	}
	if closeErr != nil {
		return nil, errors.Join(closeErr, lock.Release())
	}
	return lock, nil
}

func catalogUsageRelative(path string) (string, error) {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	outside := relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
	if err != nil || filepath.IsAbs(relative) || outside {
		return "", fmt.Errorf("price catalog path escapes usage root: %s", path)
	}
	return relative, nil
}
