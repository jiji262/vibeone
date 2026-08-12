package realtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

func (wal *segmentWAL) rotateStateLocked() (bool, error) {
	oldPaths, err := wal.statePaths()
	if err != nil {
		return false, err
	}
	required, err := wal.canonicalStateSize()
	if err != nil {
		return false, err
	}
	if required > wal.stateAdmissionLimit() || required > wal.diskBudget-wal.diskUsed {
		return false, nil
	}
	final, err := wal.publishCanonicalStateLocked()
	if err != nil {
		return false, err
	}
	if err := wal.removeOldStateFilesLocked(oldPaths, final); err != nil {
		return false, wal.recomputeUsageAfterStateError(err)
	}
	if err := wal.fsSyncRoot(); err != nil {
		return false, wal.recomputeUsageAfterStateError(err)
	}
	return true, nil
}

func (wal *segmentWAL) publishCanonicalStateLocked() (string, error) {
	wal.nextState++
	final := filepath.Join(wal.root, fmt.Sprintf("%020d%s", wal.nextState, walStateSuffix))
	file, tempPath, err := wal.fsCreateTemp("", ".state-compact")
	if err != nil {
		return "", err
	}
	if wal.stateWriteHook != nil {
		if err := wal.stateWriteHook(); err != nil {
			return "", wal.rollbackStatePublishLocked(tempPath, final, file, err)
		}
	}
	if err := wal.writeCanonicalState(file); err != nil {
		return "", wal.rollbackStatePublishLocked(tempPath, final, file, err)
	}
	if err := syncClose(file); err != nil {
		return "", wal.rollbackStatePublishLocked(tempPath, final, nil, err)
	}
	if err := wal.fsFinalize(tempPath, final); err != nil {
		return "", wal.rollbackStatePublishLocked(tempPath, final, nil, err)
	}
	info, err := wal.fileInfo(final)
	if err != nil {
		return "", wal.rollbackStatePublishLocked(tempPath, final, nil, err)
	}
	wal.statePath, wal.stateInfo = final, info
	wal.stateOffset, wal.stateBaseOffset = info.Size(), info.Size()
	return final, nil
}

func (wal *segmentWAL) removeOldStateFilesLocked(paths []string, keep string) error {
	for _, path := range paths {
		if path == keep {
			continue
		}
		if err := wal.fsRemove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (wal *segmentWAL) writeCanonicalState(file *os.File) error {
	if err := wal.writeStateFrame(file, walStateOp{Kind: stateReset}); err != nil {
		return err
	}
	entries := wal.sortedIndexEntries()
	for _, entry := range entries {
		location := entry.location
		if err := wal.writeStateFrame(file, walStateOp{Kind: statePut, ID: entry.id, Location: &location}); err != nil {
			return err
		}
		if retry, exists := wal.retries[entry.id]; exists {
			if err := wal.writeStateFrame(file, retryStateOperation(entry.id, retry)); err != nil {
				return err
			}
		}
	}
	return wal.writeStateFrame(file, walStateOp{Kind: stateSeal})
}

func (wal *segmentWAL) sortedIndexEntries() []walIndexEntry {
	entries := make([]walIndexEntry, 0, len(wal.index))
	for id, location := range wal.index {
		entries = append(entries, walIndexEntry{id: id, location: location})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].location.Order < entries[j].location.Order })
	return entries
}

func (wal *segmentWAL) canonicalStateSize() (int64, error) {
	size, err := wal.stateOperationSize(walStateOp{Kind: stateReset})
	if err != nil {
		return 0, err
	}
	for id, location := range wal.index {
		operationSize, err := wal.canonicalEntrySize(id, location)
		if err != nil {
			return 0, err
		}
		size += operationSize
	}
	sealSize, err := wal.stateOperationSize(walStateOp{Kind: stateSeal})
	return size + sealSize, err
}

func (wal *segmentWAL) canonicalEntrySize(id string, location walLocation) (int64, error) {
	size, err := wal.stateOperationSize(walStateOp{Kind: statePut, ID: id, Location: &location})
	if err != nil {
		return 0, err
	}
	if retry, exists := wal.retries[id]; exists {
		retrySize, err := wal.stateOperationSize(retryStateOperation(id, retry))
		return size + retrySize, err
	}
	return size, nil
}

func (wal *segmentWAL) writeStateFrame(file *os.File, operation walStateOp) error {
	record, err := json.Marshal(operation)
	if err != nil {
		return err
	}
	frame, err := encodeFrame(wal.schema+walStateSchema, record)
	if err != nil {
		return err
	}
	return writeFull(file, frame)
}
