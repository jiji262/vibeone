package realtime

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
)

func (wal *segmentWAL) replay(consume func(json.RawMessage) error) error {
	return wal.replayWithState(func(_ string, record json.RawMessage, _ walRetryDelta) error {
		return consume(record)
	})
}

func (wal *segmentWAL) replayWithState(consume func(string, json.RawMessage, walRetryDelta) error) error {
	entries, err := wal.pendingEntries()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		wal.replayMu.RLock()
		record, retry, exists, readErr := wal.readPendingEntry(entry)
		wal.replayMu.RUnlock()
		if !exists || os.IsNotExist(readErr) {
			continue
		}
		if readErr != nil {
			return readErr
		}
		if err := consume(entry.id, record, retry); err != nil {
			return err
		}
	}
	return nil
}

func (wal *segmentWAL) pendingEntries() ([]walIndexEntry, error) {
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	if err := wal.refreshIndexLocked(); err != nil {
		return nil, err
	}
	if err := wal.repairPendingTailLocked(); err != nil {
		return nil, err
	}
	entries := make([]walIndexEntry, 0, len(wal.index))
	for id, location := range wal.index {
		entries = append(entries, walIndexEntry{id: id, location: location})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].location.Order < entries[j].location.Order })
	return entries, nil
}

func (wal *segmentWAL) readPendingEntry(entry walIndexEntry) (json.RawMessage, walRetryDelta, bool, error) {
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return nil, walRetryDelta{}, false, err
	}
	defer lock.Release()
	if err := wal.refreshIndexLocked(); err != nil {
		return nil, walRetryDelta{}, false, err
	}
	location, exists := wal.index[entry.id]
	if !exists {
		return nil, walRetryDelta{}, false, nil
	}
	record, err := wal.readLocation(location)
	return record, wal.retries[entry.id], true, err
}

func (wal *segmentWAL) readLocation(location walLocation) (json.RawMessage, error) {
	path := filepath.Join(wal.root, location.Segment)
	file, err := wal.fsOpen(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err := file.Seek(location.Offset, io.SeekStart); err != nil {
		return nil, err
	}
	frame := make([]byte, location.Length)
	if _, err := io.ReadFull(file, frame); err != nil {
		return nil, err
	}
	record, next, err := decodeFrameAt(frame, 0, wal.schema)
	if err != nil {
		return nil, err
	}
	if int64(next) != location.Length {
		return nil, io.ErrUnexpectedEOF
	}
	return record, nil
}

func (wal *segmentWAL) count() (int64, error) {
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return 0, err
	}
	defer lock.Release()
	if err := wal.refreshIndexLocked(); err != nil {
		return 0, err
	}
	if err := wal.repairPendingTailLocked(); err != nil {
		return 0, err
	}
	return int64(len(wal.index)), nil
}

func (wal *segmentWAL) close() error {
	wal.mu.Lock()
	if !wal.closed {
		wal.closed = true
		close(wal.stopCh)
	}
	err := wal.closeActive()
	wal.mu.Unlock()
	wal.compactWG.Wait()
	return err
}
