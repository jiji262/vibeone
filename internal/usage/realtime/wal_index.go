package realtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	walStateSchema = "/state-v1"
	stateReserve   = "reserve"
	statePut       = "put"
	stateAck       = "ack"
	stateRetry     = "retry"
	stateReset     = "reset"
	stateSeal      = "seal"
)

type walRetryDelta struct {
	Attempt     uint32
	NextAttempt time.Time
	Present     bool
}

type walStateOp struct {
	Kind     string       `json:"kind"`
	ID       string       `json:"id,omitempty"`
	Bytes    int64        `json:"bytes,omitempty"`
	Location *walLocation `json:"location,omitempty"`
	Attempt  *uint32      `json:"attempt,omitempty"`
	NextAt   *time.Time   `json:"nextAttempt,omitempty"`
}

func (wal *segmentWAL) rebuildIndexLocked() error {
	// 这里不复位 quarantinePendingRotation:整文件外来 schema 隔离发生在 recover(),
	// 早于 initialize() 调用的本方法,入口复位会把它吃掉,强制轮转在主路径上就成了死码。
	// 标志由 rotateAfterQuarantineLocked 在轮转真正完成后消费,重复 rebuild 不会重演轮转。
	if err := wal.cleanupCompactionTempsLocked(); err != nil {
		return err
	}
	if err := wal.quarantineForeignSchemaLocked(); err != nil {
		return err
	}
	if err := wal.cleanupSupersededStateLocked(); err != nil {
		return err
	}
	wal.resetIndexState()
	locations, err := wal.scanDataIndexLocked()
	if err != nil {
		return err
	}
	rawIndex := cloneLocations(wal.index)
	paths, err := wal.loadStatePathsLocked(locations)
	if err != nil {
		return err
	}
	if err := wal.selectActiveStateLocked(paths); err != nil {
		return err
	}
	if err := wal.refreshStateMetadataLocked(); err != nil {
		return err
	}
	if err := wal.recoverReservedIndexLocked(rawIndex); err != nil {
		return err
	}
	wal.diskUsed, err = wal.computeDiskUsage()
	if err != nil {
		return err
	}
	if err := wal.rotateAfterQuarantineLocked(); err != nil {
		return err
	}
	return wal.recomputeStaleBytesLocked()
}

func (wal *segmentWAL) resetIndexState() {
	wal.index, wal.reserved = make(map[string]walLocation), make(map[string]int64)
	wal.reservedAt = make(map[string]walLocation)
	wal.retries = make(map[string]walRetryDelta)
	wal.segmentEnds = make(map[string]int64)
	wal.statePath, wal.stateOffset, wal.stateBaseOffset, wal.stateInfo = "", 0, 0, nil
	wal.mutationOps = 0
}

func (wal *segmentWAL) loadStatePathsLocked(valid map[string]string) ([]string, error) {
	paths, err := wal.statePaths()
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		if err := wal.applyStateFileLocked(path, valid); err != nil {
			return nil, err
		}
		wal.noteStateNumber(path)
	}
	return paths, nil
}

func (wal *segmentWAL) selectActiveStateLocked(paths []string) error {
	if len(paths) == 0 {
		return wal.createStateFileLocked()
	}
	wal.statePath = paths[len(paths)-1]
	info, err := wal.fileInfo(wal.statePath)
	if err != nil {
		return err
	}
	wal.stateOffset = info.Size()
	wal.stateBaseOffset, wal.mutationOps, err = wal.stateJournalMetricsLocked(wal.statePath)
	return err
}

func (wal *segmentWAL) scanDataIndexLocked() (map[string]string, error) {
	paths, err := wal.segmentPaths()
	if err != nil {
		return nil, err
	}
	locations := make(map[string]string)
	for _, path := range paths {
		wal.noteSegmentNumber(path)
		records, readErr := wal.readLocatedSegment(path, true)
		if readErr != nil {
			return nil, readErr
		}
		for _, record := range records {
			id, identifyErr := wal.identify(record.data)
			if identifyErr != nil {
				return nil, identifyErr
			}
			wal.nextOrder++
			record.location.Order = wal.nextOrder
			wal.index[id] = record.location
			locations[locationKey(record.location)] = id
			wal.noteSegmentEnd(record.location)
		}
	}
	return locations, nil
}

func (wal *segmentWAL) applyStateFileLocked(path string, valid map[string]string) error {
	data, records, err := wal.loadStateRecordsLocked(path)
	if err != nil {
		return err
	}
	for _, record := range records {
		if err := wal.applyStateRecord(record, valid); err != nil {
			return err
		}
	}
	if path == wal.statePath || wal.statePath == "" {
		wal.stateOffset = int64(len(data))
	}
	return nil
}

func (wal *segmentWAL) loadStateRecordsLocked(path string) ([]byte, []json.RawMessage, error) {
	data, err := wal.readBoundedFile(path, max(wal.diskBudget, int64(maxFramePayload+walFrameOverhead)))
	if err != nil {
		return nil, nil, err
	}
	records, offset, decodeErr := decodeFrames(data, wal.schema+walStateSchema)
	if decodeErr != nil {
		corrupt := corruptStateData{path: path, data: data, records: records, offset: offset, cause: decodeErr}
		return wal.recoverCorruptStateLocked(corrupt)
	}
	unsealed, err := wal.rejectUnsealedCanonicalLocked(path, data, records)
	if err != nil || unsealed {
		return nil, nil, err
	}
	return data, records, nil
}

type corruptStateData struct {
	path    string
	data    []byte
	records []json.RawMessage
	offset  int
	cause   error
}

func (wal *segmentWAL) recoverCorruptStateLocked(corrupt corruptStateData) ([]byte, []json.RawMessage, error) {
	reset, err := stateRecordsContainReset(corrupt.records)
	if err != nil {
		return nil, nil, err
	}
	if reset && !stateRecordsContainKind(corrupt.records, stateSeal) {
		corrupt.offset, corrupt.records = 0, nil
	}
	tail := corruptTailData{path: corrupt.path, tail: corrupt.data[corrupt.offset:],
		offset: int64(corrupt.offset), cause: corrupt.cause}
	if err := wal.quarantineTail(tail); err != nil {
		return nil, nil, err
	}
	return corrupt.data[:corrupt.offset], corrupt.records, nil
}

func (wal *segmentWAL) refreshIndexLocked() error {
	paths, err := wal.statePaths()
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return wal.rebuildIndexLocked()
	}
	latest := paths[len(paths)-1]
	if latest != wal.statePath {
		return wal.reloadIndexLocked(latest)
	}
	info, err := wal.fileInfo(wal.statePath)
	if err != nil {
		return err
	}
	if wal.stateInfo == nil || !os.SameFile(wal.stateInfo, info) || info.Size() < wal.stateOffset {
		return wal.reloadIndexLocked(wal.statePath)
	}
	if info.Size() == wal.stateOffset {
		return nil
	}
	return wal.applyStateSuffixLocked(info.Size())
}

func (wal *segmentWAL) reloadIndexLocked(path string) error {
	if err := wal.loadCanonicalIndexLocked(path); err == nil {
		return nil
	}
	return wal.rebuildIndexLocked()
}

func (wal *segmentWAL) applyStateSuffixLocked(size int64) error {
	data, err := wal.readBoundedFile(wal.statePath, max(wal.diskBudget, size))
	if err != nil {
		return err
	}
	start := wal.stateOffset
	records, offset, decodeErr := decodeFrames(data[start:], wal.schema+walStateSchema)
	for _, record := range records {
		if err := wal.applyStateRecord(record, nil); err != nil {
			return err
		}
	}
	wal.mutationOps += len(records)
	wal.stateOffset = start + int64(offset)
	if decodeErr != nil {
		tail := corruptTailData{path: wal.statePath, tail: data[wal.stateOffset:], offset: wal.stateOffset, cause: decodeErr}
		if err := wal.quarantineTail(tail); err != nil {
			return err
		}
	}
	wal.diskUsed, err = wal.computeDiskUsage()
	if err != nil {
		return err
	}
	return wal.refreshStateMetadataLocked()
}

func (wal *segmentWAL) statePaths() ([]string, error) {
	entries, err := wal.fsReadDir()
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), walStateSuffix) {
			paths = append(paths, filepath.Join(wal.root, entry.Name()))
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func (wal *segmentWAL) noteStateNumber(path string) {
	var number uint64
	if _, err := fmt.Sscanf(filepath.Base(path), "%d"+walStateSuffix, &number); err == nil {
		wal.nextState = max(wal.nextState, number)
	}
}

func (wal *segmentWAL) refreshStateMetadataLocked() error {
	info, err := wal.fileInfo(wal.statePath)
	if err == nil {
		wal.stateInfo = info
	}
	return err
}
