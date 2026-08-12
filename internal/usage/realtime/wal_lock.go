package realtime

import (
	"os"

	"cursor/internal/filelock"
)

func (wal *segmentWAL) prepareProcessLock() error {
	file, err := wal.fsOpen(wal.lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

func (wal *segmentWAL) acquireProcessLock() (*filelock.Lock, error) {
	file, err := wal.fsOpen(wal.lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	lock, err := filelock.AcquireFile(file)
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		lock.Release()
		return nil, closeErr
	}
	return lock, nil
}

func (wal *segmentWAL) withProcessLock(action func() error) error {
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	return action()
}
