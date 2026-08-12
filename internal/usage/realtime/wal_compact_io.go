package realtime

import (
	"errors"
	"os"
)

func (wal *segmentWAL) discardCompactionFileLocked(path string, file *os.File, cause error) error {
	var closeErr error
	if file != nil {
		closeErr = file.Close()
	}
	removeErr := wal.fsRemove(path)
	if os.IsNotExist(removeErr) {
		removeErr = nil
	}
	syncErr := wal.fsSyncRoot()
	wal.diskUsed, _ = wal.computeDiskUsage()
	cleanupErr := errors.Join(closeErr, removeErr, syncErr)
	if removeErr != nil || syncErr != nil {
		wal.poisoned = errors.Join(cause, cleanupErr)
		return wal.poisoned
	}
	return errors.Join(cause, closeErr)
}
