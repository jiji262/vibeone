package realtime

import (
	"encoding/json"
	"sort"
)

func (wal *segmentWAL) cleanupSupersededStateLocked() error {
	paths, err := wal.statePaths()
	if err != nil || len(paths) < 2 {
		return err
	}
	canonical, err := wal.isSealedCanonicalFile(paths[len(paths)-1])
	if err != nil || !canonical {
		return err
	}
	if err := wal.removeOldStateFilesLocked(paths, paths[len(paths)-1]); err != nil {
		return err
	}
	return wal.fsSyncRoot()
}

func (wal *segmentWAL) isSealedCanonicalFile(path string) (bool, error) {
	data, err := wal.readBoundedFile(path, max(wal.diskBudget, int64(maxFramePayload+walFrameOverhead)))
	if err != nil {
		return false, err
	}
	records, _, err := decodeFrames(data, wal.schema+walStateSchema)
	if err != nil {
		return false, nil
	}
	return recordsStartWithReset(records) && stateRecordsContainKind(records, stateSeal), nil
}

func cloneLocations(source map[string]walLocation) map[string]walLocation {
	result := make(map[string]walLocation, len(source))
	for id, location := range source {
		result[id] = location
	}
	return result
}

func (wal *segmentWAL) recoverReservedIndexLocked(raw map[string]walLocation) error {
	entries := make([]walIndexEntry, 0, len(wal.reserved))
	for id, expected := range wal.reserved {
		location, exists := raw[id]
		reservedAt, positioned := wal.reservedAt[id]
		if exists && positioned && location.Length == expected && samePhysicalLocation(location, reservedAt) {
			entries = append(entries, walIndexEntry{id: id, location: location})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].location.Order < entries[j].location.Order })
	for _, entry := range entries {
		location := entry.location
		if _, err := wal.appendStateLocked(walStateOp{Kind: statePut, ID: entry.id, Location: &location}); err != nil {
			return err
		}
	}
	wal.reserved = make(map[string]int64)
	wal.reservedAt = make(map[string]walLocation)
	return nil
}

func (wal *segmentWAL) rejectUnsealedCanonicalLocked(path string, data []byte, records []json.RawMessage) (bool, error) {
	if !stateRecordsContainKind(records, stateReset) || stateRecordsContainKind(records, stateSeal) {
		return false, nil
	}
	tail := corruptTailData{path: path, tail: data, offset: 0, cause: errStateUnsealed}
	return true, wal.quarantineTail(tail)
}
