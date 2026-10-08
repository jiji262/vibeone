package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const fileLockRetryInterval = 10 * time.Millisecond

// ErrLocked 表示唯一一次非阻塞尝试时锁已被别的打开实例持有。
var ErrLocked = errors.New("file lock is held")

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

// TryAcquireFile 对 file 只做一次非阻塞加锁,不重试、不等待:锁被占返回 ErrLocked,
// 其余失败(含 nil、已关闭的 file)返回不属于 ErrLocked 的错误。与 AcquireFile 一样,
// 锁持有独立的副本,调用方随后可以关闭 file。
func TryAcquireFile(file *os.File) (*Lock, error) {
	if file == nil {
		return nil, fmt.Errorf("lock file is nil")
	}
	release, err := tryAcquireFileOS(file)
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
