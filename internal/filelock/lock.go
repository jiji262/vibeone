package filelock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const fileLockRetryInterval = 10 * time.Millisecond

// Lock represents an exclusive cross-process lock.
type Lock struct {
	release func() error
	once    sync.Once
	err     error
}

// Acquire blocks until the current user owns the lock identified by path.
func Acquire(path string) (*Lock, error) {
	return AcquireContext(context.Background(), path)
}

// AcquireContext blocks until the current user owns path or ctx is canceled.
func AcquireContext(ctx context.Context, path string) (*Lock, error) {
	if ctx == nil {
		return nil, fmt.Errorf("lock context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path == "" {
		return nil, fmt.Errorf("lock path is empty")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve lock path: %w", err)
	}
	release, err := acquireContextOS(ctx, filepath.Clean(absolute))
	if err != nil {
		return nil, err
	}
	return &Lock{release: release}, nil
}

// AcquireFile locks the regular file represented by file. The lock owns an
// independent duplicate, so the caller may close file after this call.
func AcquireFile(file *os.File) (*Lock, error) {
	return AcquireFileContext(context.Background(), file)
}

// AcquireFileContext locks file without leaving a blocked waiter after ctx is canceled.
func AcquireFileContext(ctx context.Context, file *os.File) (*Lock, error) {
	if ctx == nil {
		return nil, fmt.Errorf("lock context is nil")
	}
	if file == nil {
		return nil, fmt.Errorf("lock file is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := acquireFileContextOS(ctx, file)
	if err != nil {
		return nil, err
	}
	return &Lock{release: release}, nil
}

func waitForFileLockRetry(ctx context.Context) error {
	timer := time.NewTimer(fileLockRetryInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Release relinquishes the lock. Repeated calls return the first result.
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	l.once.Do(func() { l.err = invokeRelease(l.release) })
	return l.err
}

func invokeRelease(release func() error) (err error) {
	if release == nil {
		return nil
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if recoveredErr, ok := recovered.(error); ok {
				err = recoveredErr
				return
			}
			err = fmt.Errorf("%v", recovered)
		}
	}()
	return release()
}
