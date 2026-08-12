package overlay

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

func (m *Manager) withOriginalExporterLock(
	ctx context.Context,
	source Source,
	operation func() error,
) (err error) {
	lock, err := acquireOriginalExporterLock(ctx, m.lockPath(source))
	if err != nil {
		return err
	}
	defer func() {
		if recover() != nil {
			err = errors.Join(err, errors.New("overlay operation panic"))
		}
		err = errors.Join(err, lock.Release())
	}()
	return operation()
}

func acquireOriginalExporterLock(ctx context.Context, path string) (*filelock.Lock, error) {
	relative, inside := usageRelative(path)
	if !inside {
		return filelock.AcquireContext(ctx, path)
	}
	if err := appdata.EnsureUsageSubdir(filepath.Dir(relative)); err != nil {
		return nil, fmt.Errorf("prepare overlay lock directory: %w", err)
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDWR|os.O_CREATE, appdata.UsageFileMode())
	if err != nil {
		return nil, fmt.Errorf("open secure overlay lock: %w", err)
	}
	lock, acquireErr := filelock.AcquireFileContext(ctx, file)
	closeErr := file.Close()
	if acquireErr != nil {
		return nil, errors.Join(acquireErr, closeErr)
	}
	if closeErr != nil {
		_ = lock.Release()
		return nil, closeErr
	}
	return lock, nil
}
