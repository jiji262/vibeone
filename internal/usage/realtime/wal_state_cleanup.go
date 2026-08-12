package realtime

import (
	"errors"
	"os"
)

func (wal *segmentWAL) rollbackStatePublishLocked(tempPath, final string, file *os.File, cause error) error {
	var closeErr error
	if file != nil {
		closeErr = file.Close()
	}
	tempErr := ignoreMissing(wal.fsRemoveTemp(tempPath))
	finalErr := ignoreMissing(wal.fsRemove(final))
	syncErr := wal.fsSyncRoot()
	usageErr := wal.refreshDiskUsageLocked()
	cleanupErr := errors.Join(closeErr, tempErr, finalErr, syncErr, usageErr)
	if tempErr != nil || finalErr != nil || syncErr != nil || usageErr != nil {
		wal.poisoned = errors.Join(cause, cleanupErr)
		return wal.poisoned
	}
	return errors.Join(cause, closeErr)
}

func (wal *segmentWAL) recomputeUsageAfterStateError(cause error) error {
	usageErr := wal.refreshDiskUsageLocked()
	wal.poisoned = errors.Join(cause, usageErr)
	return wal.poisoned
}

func (wal *segmentWAL) refreshDiskUsageLocked() error {
	used, err := wal.computeDiskUsage()
	if err == nil {
		wal.diskUsed = used
	}
	return err
}

func ignoreMissing(err error) error {
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
