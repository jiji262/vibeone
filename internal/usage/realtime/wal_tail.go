package realtime

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func (wal *segmentWAL) repairSegmentTail(path string, info os.FileInfo) (os.FileInfo, error) {
	expected := wal.segmentEnds[filepath.Base(path)]
	if info.Size() < expected {
		return nil, io.ErrUnexpectedEOF
	}
	if info.Size() == expected {
		return info, nil
	}
	recoveredEnd, err := wal.recoverReservedTail(path, expected, info.Size())
	if err != nil {
		return nil, err
	}
	if recoveredEnd < info.Size() {
		if err := wal.fsTruncate(path, recoveredEnd); err != nil {
			wal.poisoned = err
			return nil, err
		}
		wal.diskUsed, _ = wal.computeDiskUsage()
	}
	return wal.fileInfo(path)
}

func (wal *segmentWAL) recoverReservedTail(path string, start, size int64) (int64, error) {
	data, err := wal.readFileRange(path, start, size-start)
	if err != nil {
		return start, err
	}
	offset := 0
	for offset < len(data) {
		record, next, decodeErr := decodeFrameAt(data, offset, wal.schema)
		if decodeErr != nil {
			break
		}
		id, identifyErr := wal.identify(record)
		length := int64(next - offset)
		expected, reserved := wal.reservedAt[id]
		actual := walLocation{Segment: filepath.Base(path), Offset: start + int64(offset), Length: length}
		if identifyErr != nil || !reserved || wal.reserved[id] != length || !samePhysicalLocation(actual, expected) {
			break
		}
		wal.nextOrder++
		location := walLocation{Segment: filepath.Base(path), Offset: start + int64(offset), Length: length, Order: wal.nextOrder}
		if _, err := wal.appendStateLocked(walStateOp{Kind: statePut, ID: id, Location: &location}); err != nil {
			return start + int64(offset), err
		}
		offset = next
	}
	return start + int64(offset), nil
}

func (wal *segmentWAL) planDataAppendLocked(length int64) (walLocation, error) {
	paths, err := wal.segmentPaths()
	if err != nil {
		return walLocation{}, err
	}
	if len(paths) > 0 {
		path := paths[len(paths)-1]
		wal.noteSegmentNumber(path)
		info, err := wal.fileInfo(path)
		if err != nil {
			return walLocation{}, err
		}
		if info.Size() < wal.limit && (info.Size() == 0 || info.Size()+length <= wal.limit) {
			return walLocation{Segment: filepath.Base(path), Offset: info.Size(), Length: length}, nil
		}
	}
	segment := fmt.Sprintf("%020d.wal", wal.nextSegment+1)
	return walLocation{Segment: segment, Length: length}, nil
}

func samePhysicalLocation(left, right walLocation) bool {
	return left.Segment == right.Segment && left.Offset == right.Offset && left.Length == right.Length
}

func (wal *segmentWAL) readFileRange(path string, offset, length int64) ([]byte, error) {
	file, err := wal.fsOpen(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	data := make([]byte, length)
	_, err = io.ReadFull(file, data)
	return data, err
}
