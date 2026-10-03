package realtime

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"
)

type corruptTailData struct {
	path   string
	tail   []byte
	offset int64
	cause  error
}

type locatedRecord struct {
	data     json.RawMessage
	location walLocation
}

func (wal *segmentWAL) recover() error {
	if err := wal.quarantineForeignSchemaLocked(); err != nil {
		return err
	}
	paths, err := wal.segmentPaths()
	if err != nil {
		return err
	}
	for _, path := range paths {
		wal.noteSegmentNumber(path)
		_, err := wal.readSegment(path, wal.identify != nil)
		if err != nil && (wal.identify != nil || errors.Is(err, ErrSegmentTooLarge)) {
			return err
		}
	}
	return nil
}

func (wal *segmentWAL) readSegment(path string, quarantine bool) ([]json.RawMessage, error) {
	records, err := wal.readLocatedSegment(path, quarantine)
	result := make([]json.RawMessage, 0, len(records))
	for _, record := range records {
		result = append(result, record.data)
	}
	return result, err
}

func (wal *segmentWAL) readLocatedSegment(path string, quarantine bool) ([]locatedRecord, error) {
	data, err := wal.readBoundedFile(path, wal.maxSegmentSize)
	if err != nil {
		return nil, err
	}
	wal.decodeCount.Add(1)
	records, offset, err := decodeLocatedFrames(data, wal.schema, filepath.Base(path))
	if err == nil && int64(len(data)) > wal.limit && len(records) != 1 {
		err = fmt.Errorf("%w: oversized segment contains %d records", ErrSegmentTooLarge, len(records))
	}
	if err == nil || errors.Is(err, ErrSegmentTooLarge) || !quarantine {
		return records, err
	}
	tail := corruptTailData{path: path, tail: data[offset:], offset: int64(offset), cause: err}
	if quarantineErr := wal.quarantineTail(tail); quarantineErr != nil {
		return nil, quarantineErr
	}
	return records, nil
}

func (wal *segmentWAL) readBoundedFile(path string, limit int64) ([]byte, error) {
	file, err := wal.fsOpen(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%w: segment=%d limit=%d", ErrSegmentTooLarge, info.Size(), limit)
	}
	return io.ReadAll(io.LimitReader(file, limit+1))
}

func decodeLocatedFrames(data []byte, schema, segment string) ([]locatedRecord, int, error) {
	records := make([]locatedRecord, 0)
	for offset := 0; offset < len(data); {
		start := offset
		record, next, err := decodeFrameAt(data, offset, schema)
		if err != nil {
			return records, start, err
		}
		records = append(records, locatedRecord{data: record,
			location: walLocation{Segment: segment, Offset: int64(start), Length: int64(next - start)}})
		offset = next
	}
	return records, len(data), nil
}

func decodeFrames(data []byte, schema string) ([]json.RawMessage, int, error) {
	located, offset, err := decodeLocatedFrames(data, schema, "")
	records := make([]json.RawMessage, 0, len(located))
	for _, record := range located {
		records = append(records, record.data)
	}
	return records, offset, err
}

func decodeFrameAt(data []byte, offset int, schema string) (json.RawMessage, int, error) {
	if len(data)-offset < 4 {
		return nil, offset, io.ErrUnexpectedEOF
	}
	length := int(binary.BigEndian.Uint32(data[offset : offset+4]))
	payloadStart, payloadEnd := offset+4, offset+4+length
	if length > maxFramePayload || payloadEnd+4 > len(data) {
		return nil, offset, io.ErrUnexpectedEOF
	}
	payload := data[payloadStart:payloadEnd]
	if crc32.ChecksumIEEE(payload) != binary.BigEndian.Uint32(data[payloadEnd:payloadEnd+4]) {
		return nil, offset, ErrChecksum
	}
	var envelope walEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return nil, offset, err
	}
	if envelope.Schema != schema {
		return nil, offset, ErrSchemaMismatch
	}
	return envelope.Record, payloadEnd + 4, nil
}

func encodeFrame(schema string, record json.RawMessage) ([]byte, error) {
	payload, err := json.Marshal(walEnvelope{Schema: schema, Record: record})
	if err != nil {
		return nil, err
	}
	if len(payload) > maxFramePayload {
		return nil, fmt.Errorf("realtime WAL record exceeds %d bytes", maxFramePayload)
	}
	frame := make([]byte, 4+len(payload)+4)
	binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
	copy(frame[4:], payload)
	binary.BigEndian.PutUint32(frame[4+len(payload):], crc32.ChecksumIEEE(payload))
	return frame, nil
}

// quarantineTail 把坏尾字节挪进隔离区再截断源文件。淘汰必须跟在这里,不只跟在
// 外来 schema 隔离后面:.corrupt 每个自成一组、只进不出,累积到上限后容量错误会把
// capture spool 判成不可恢复,重启也不自愈(spec §4.1「每次隔离或坏尾隔离后执行淘汰」)。
func (wal *segmentWAL) quarantineTail(tail corruptTailData) error {
	if err := wal.reserveQuarantineBudget(int64(len(tail.tail))); err != nil {
		return err
	}
	if err := wal.fsEnsureSubdir("quarantine"); err != nil {
		return err
	}
	quarantinePath, err := wal.writeQuarantineArtifact(tail)
	if err != nil {
		return err
	}
	if err := wal.fsTruncate(tail.path, tail.offset); err != nil {
		return wal.rollbackQuarantineArtifact(quarantinePath, err)
	}
	wal.corruptions = append(wal.corruptions, CorruptTail{tail.path, quarantinePath, tail.offset, tail.cause.Error()})
	wal.quarantinePendingRotation = true
	// keep 传本次产物所属的组名:坏尾文件各自成组,组名就是它的文件名。
	if err := wal.evictQuarantineLocked(quarantineGroupName(filepath.Base(quarantinePath))); err != nil {
		return err
	}
	return wal.fsSyncRoot()
}

func (wal *segmentWAL) writeQuarantineArtifact(tail corruptTailData) (string, error) {
	name := filepath.Base(tail.path) + "-" + uuid.NewString() + ".corrupt"
	file, tempPath, err := wal.fsCreateTemp("quarantine", name)
	if err != nil {
		return "", err
	}
	if err := writeFull(file, tail.tail); err != nil {
		return "", wal.rollbackQuarantineTemp(tempPath, file, err)
	}
	if err := syncClose(file); err != nil {
		return "", wal.rollbackQuarantineTemp(tempPath, nil, err)
	}
	if err := wal.fsSyncSubdir("quarantine"); err != nil {
		return "", wal.rollbackQuarantineTemp(tempPath, nil, err)
	}
	return wal.fsAbsolute(tempPath), nil
}

func (wal *segmentWAL) rotateIfNeeded(additional int64) error {
	if wal.active == nil || wal.activeSize == 0 || wal.activeSize+additional <= wal.limit {
		return nil
	}
	return wal.closeActive()
}

func (wal *segmentWAL) createSegment() error {
	wal.nextSegment++
	path := filepath.Join(wal.root, fmt.Sprintf("%020d.wal", wal.nextSegment))
	file, err := wal.fsOpen(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	wal.active, wal.activePath, wal.activeSize = file, path, 0
	return wal.fsSyncRoot()
}

func (wal *segmentWAL) reopenActive() error {
	paths, err := wal.segmentPaths()
	if err != nil || len(paths) == 0 {
		return err
	}
	path := paths[len(paths)-1]
	wal.noteSegmentNumber(path)
	info, err := wal.fileInfo(path)
	if err != nil {
		return err
	}
	info, err = wal.repairSegmentTail(path, info)
	if err != nil || info.Size() >= wal.limit {
		return err
	}
	file, err := wal.fsOpen(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	wal.active, wal.activePath, wal.activeSize = file, path, info.Size()
	return nil
}

func (wal *segmentWAL) closeActive() error {
	if wal.active == nil {
		return nil
	}
	err := wal.active.Close()
	wal.active, wal.activePath, wal.activeSize = nil, "", 0
	return err
}

func (wal *segmentWAL) segmentPaths() ([]string, error) {
	entries, err := wal.fsReadDir()
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".wal") {
			paths = append(paths, filepath.Join(wal.root, entry.Name()))
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func (wal *segmentWAL) noteSegmentNumber(path string) {
	var number uint64
	if _, err := fmt.Sscanf(filepath.Base(path), "%d.wal", &number); err == nil && number > wal.nextSegment {
		wal.nextSegment = number
	}
}

func writeFull(writer io.Writer, data []byte) error {
	written, err := writer.Write(data)
	if err == nil && written != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func syncClose(file *os.File) error {
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
