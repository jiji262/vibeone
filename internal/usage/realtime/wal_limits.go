package realtime

import (
	"encoding/json"
	"fmt"
)

func (wal *segmentWAL) validateFrameSize(frame []byte) error {
	if int64(len(frame)) <= wal.maxSegmentSize {
		return nil
	}
	return fmt.Errorf("%w: frame=%d limit=%d", ErrRecordTooLarge, len(frame), wal.maxSegmentSize)
}

func oversizedSegmentLimit(limit int64) int64 {
	maximumFrame := int64(maxFramePayload + walFrameOverhead)
	if limit > maximumFrame/oversizedSegmentMultiplier {
		return max(limit, maximumFrame)
	}
	return limit * oversizedSegmentMultiplier
}

func (wal *segmentWAL) segmentFrames(records []json.RawMessage) ([][]byte, error) {
	frames := make([][]byte, 0, len(records))
	var total int64
	for _, record := range records {
		frame, err := encodeFrame(wal.schema, record)
		if err != nil {
			return nil, err
		}
		frameSize := int64(len(frame))
		if frameSize > wal.maxSegmentSize-total {
			return nil, fmt.Errorf("%w: segment exceeds %d", ErrRecordTooLarge, wal.maxSegmentSize)
		}
		total += frameSize
		frames = append(frames, frame)
	}
	if total > wal.limit && len(frames) != 1 {
		return nil, fmt.Errorf("%w: oversized segment contains %d records", ErrRecordTooLarge, len(frames))
	}
	return frames, nil
}
