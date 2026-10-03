package realtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

const (
	SegmentSizeLimit           = 16 << 20
	CaptureEnvelopeSizeLimit   = 64 << 20
	CaptureSpoolDiskBudget     = 288 << 20
	FanoutSpoolDiskBudget      = 256 << 20
	WALMutationReserve         = 32 << 20
	maxFramePayload            = 256 << 20
	oversizedSegmentMultiplier = 8
	walFrameOverhead           = 8
	defaultCompactAfterOps     = 2048
	walStateSuffix             = ".state"
	quarantineDirName          = "quarantine"
	// QuarantineDiskLimit 是隔离区自己的上限:它不计入 spool 磁盘预算,
	// 否则隔离字节会挤掉采集准入额度且永远不可回收。
	QuarantineDiskLimit = 128 << 20
	quarantineMaxGroups = 16
)

const (
	CaptureSpoolKind = "capture"
	FanoutSpoolKind  = "fanout"
)

var (
	ErrSchemaMismatch         = errors.New("realtime WAL schema mismatch")
	ErrChecksum               = errors.New("realtime WAL checksum mismatch")
	ErrRecordNotFound         = errors.New("realtime WAL record not found")
	ErrRecordTooLarge         = errors.New("realtime WAL record exceeds segment limit")
	ErrSegmentTooLarge        = errors.New("realtime WAL segment exceeds size limit")
	ErrSpoolCapacity          = errors.New("realtime WAL disk capacity exhausted")
	ErrProductionRootOverride = errors.New("production realtime WAL root cannot be overridden")
)

type walEnvelope struct {
	Schema string          `json:"schema"`
	Record json.RawMessage `json:"record"`
}

type walLocation struct {
	Segment string `json:"segment"`
	Offset  int64  `json:"offset"`
	Length  int64  `json:"length"`
	Order   uint64 `json:"order"`
}

type walIndexEntry struct {
	id       string
	location walLocation
}

// CorruptTail identifies bytes isolated from an otherwise valid WAL file.
type CorruptTail struct {
	Segment        string
	QuarantinePath string
	Offset         int64
	Cause          string
}

// SpoolCapacityError distinguishes terminal capture gaps from reclaimable pressure.
type SpoolCapacityError struct {
	Spool       string
	Used        int64
	Required    int64
	Limit       int64
	Reclaimable bool
}

func (err *SpoolCapacityError) Error() string {
	return fmt.Sprintf("%s: spool=%s used=%d required=%d limit=%d", ErrSpoolCapacity, err.Spool, err.Used, err.Required, err.Limit)
}

func (err *SpoolCapacityError) Unwrap() error { return ErrSpoolCapacity }
func (err *SpoolCapacityError) Irrecoverable() bool {
	return err.Spool == CaptureSpoolKind && !err.Reclaimable
}
func (err *SpoolCapacityError) GapReason() string { return "capture_spool_capacity" }

type segmentWAL struct {
	root, relativeRoot, schema, spoolKind string
	lockPath, statePath                   string
	limit, maxSegmentSize, diskBudget     int64
	quarantineLimit, quarantineGroupLimit int64
	secure                                bool
	mu                                    sync.Mutex
	replayMu                              sync.RWMutex
	active                                *os.File
	activePath                            string
	activeSize, diskUsed, staleBytes      int64
	nextSegment, nextState, nextOrder     uint64
	identify                              func(json.RawMessage) (string, error)
	index                                 map[string]walLocation
	reserved                              map[string]int64
	reservedAt                            map[string]walLocation
	retries                               map[string]walRetryDelta
	segmentEnds                           map[string]int64
	poisoned                              error
	corruptions                           []CorruptTail
	stateOffset, stateBaseOffset          int64
	stateInfo                             os.FileInfo
	mutationOps, compactAfterOps          int
	compactCh, stopCh                     chan struct{}
	compactWG                             sync.WaitGroup
	closed, quarantinePendingRotation     bool
	decodeCount, compactions              atomic.Uint64
	syncSubdirHook                        func(string) error
	compactionWriteHook                   func() error
	stateWriteHook                        func() error
	truncateHook                          func(string, int64) error
	moveHook                              func(string, string) error
}

func openSegmentWAL(root, schema string, limit int64) (*segmentWAL, error) {
	if limit <= 0 {
		limit = SegmentSizeLimit
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	wal := &segmentWAL{root: root, schema: schema, limit: limit,
		maxSegmentSize: oversizedSegmentLimit(limit), lockPath: filepath.Join(root, ".spool.lock"),
		quarantineLimit: QuarantineDiskLimit, quarantineGroupLimit: quarantineMaxGroups}
	if err := wal.prepareProcessLock(); err != nil {
		return nil, err
	}
	if err := wal.withProcessLock(wal.recover); err != nil {
		return nil, err
	}
	return wal, nil
}

func (wal *segmentWAL) initialize(kind string, budget int64, identify func(json.RawMessage) (string, error)) error {
	wal.spoolKind, wal.diskBudget, wal.identify = kind, budget, identify
	wal.index, wal.reserved = make(map[string]walLocation), make(map[string]int64)
	wal.reservedAt = make(map[string]walLocation)
	wal.compactAfterOps = defaultCompactAfterOps
	if budget <= wal.mutationReserve() {
		return fmt.Errorf("%w: budget=%d reserve=%d", ErrSpoolCapacity, budget, wal.mutationReserve())
	}
	if err := wal.withProcessLock(wal.rebuildIndexLocked); err != nil {
		return err
	}
	if wal.staleBytes > 0 {
		if err := wal.compact(); err != nil {
			return err
		}
	}
	wal.compactCh, wal.stopCh = make(chan struct{}, 1), make(chan struct{})
	wal.compactWG.Add(1)
	go wal.compactionLoop()
	wal.scheduleCompactionLocked()
	return nil
}

func (wal *segmentWAL) segmentDecodeCount() uint64 { return wal.decodeCount.Load() }
func (wal *segmentWAL) compactionCount() uint64    { return wal.compactions.Load() }

func (wal *segmentWAL) QuarantinedTails() []CorruptTail {
	wal.mu.Lock()
	defer wal.mu.Unlock()
	result := make([]CorruptTail, len(wal.corruptions))
	copy(result, wal.corruptions)
	return result
}
