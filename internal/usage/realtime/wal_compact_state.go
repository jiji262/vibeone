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

// rotateAfterQuarantineLocked 在本次打开期间隔离过外来 schema 整文件或坏尾
// (含尾部混入外来 schema)时强制轮转一次 canonical state,清掉可能指向已挪走
// 或被截断字节的悬空 put。标志在这里被消费:轮转成功即清零,后续没有新隔离的
// rebuild 不会重演轮转;轮转因预算放不下而跳过时保留标志,留给下一次 rebuild 再试,
// 否则这次隔离留下的悬空 put 永远没人清。
//
// 轮转会重写 canonical state 并删掉旧文件,diskUsed 必须跟着重算——与
// compactCurrentStateLocked 在 rotateStateLocked 之后无条件重算 diskUsed 是同一既定
// 模式;不重算会让 diskUsed 偏高,窄窗口内可能把容量误判为不可恢复。
func (wal *segmentWAL) rotateAfterQuarantineLocked() error {
	if !wal.quarantinePendingRotation {
		return nil
	}
	rotated, err := wal.rotateStateLocked()
	if err != nil || !rotated {
		return err
	}
	wal.quarantinePendingRotation = false
	diskUsed, err := wal.computeDiskUsage()
	if err != nil {
		return err
	}
	wal.diskUsed = diskUsed
	return nil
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
