package realtime

import (
	"errors"
	"os"
)

func (wal *segmentWAL) rollbackQuarantineTemp(path string, file *os.File, cause error) error {
	var closeErr error
	if file != nil {
		closeErr = file.Close()
	}
	removeErr := ignoreMissing(wal.fsRemoveTemp(path))
	subdirErr := wal.fsSyncSubdir("quarantine")
	rootErr := wal.fsSyncRoot()
	usageErr := wal.refreshDiskUsageLocked()
	cleanupErr := errors.Join(closeErr, removeErr, subdirErr, rootErr, usageErr)
	if removeErr != nil || subdirErr != nil || rootErr != nil || usageErr != nil {
		wal.poisoned = errors.Join(cause, cleanupErr)
		return wal.poisoned
	}
	return errors.Join(cause, closeErr)
}

func (wal *segmentWAL) rollbackQuarantineArtifact(path string, cause error) error {
	removeErr := wal.fsRemove(path)
	if os.IsNotExist(removeErr) {
		removeErr = nil
	}
	subdirErr := wal.fsSyncSubdir("quarantine")
	rootErr := wal.fsSyncRoot()
	cleanupErr := errors.Join(removeErr, subdirErr, rootErr)
	if cleanupErr != nil {
		wal.poisoned = errors.Join(cause, cleanupErr)
		return wal.poisoned
	}
	return cause
}
