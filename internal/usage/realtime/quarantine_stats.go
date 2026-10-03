package realtime

import (
	"sync"
	"time"

	"cursor/internal/appdata"
)

// QuarantineStats 描述隔离区现状。按磁盘计算,不依赖某个实例的内存记录:
// 第一个打开 spool 的实例才会真正隔离,其余实例也要能看到结果。
type QuarantineStats struct {
	Groups int64     `json:"groups"`
	Bytes  int64     `json:"bytes"`
	LastAt time.Time `json:"lastAt"`
}

// 隔离区事件的四种形态,互斥,填进 QuarantineEvent.Kind。
const (
	// QuarantineKindQuarantined:外来 schema 整组挪进隔离区。
	QuarantineKindQuarantined = "quarantined"
	// QuarantineKindEvicted:淘汰删掉了一整组。
	QuarantineKindEvicted = "evicted"
	// QuarantineKindRetained:淘汰跑完仍超出上限(通常是保留组自己就超限),保留不删。
	// 此时 Group 是被保留的组,Bytes 是淘汰之后的隔离区总字节数,Files 无意义。
	QuarantineKindRetained = "retained"
	// QuarantineKindBlocked:这一组因权限被拒删不掉,跳过它继续淘汰下一组。
	QuarantineKindBlocked = "blocked"
)

// QuarantineEvent 是隔离与淘汰的通知。realtime 不导入 logger,
// 由 internal/app 注册观察者写日志。
type QuarantineEvent struct {
	Spool  string
	Group  string
	Schema string
	Files  int
	Bytes  int64
	Kind   string
}

var (
	quarantineObserverMu sync.RWMutex
	quarantineObserver   func(QuarantineEvent)
)

func SetQuarantineObserver(observer func(QuarantineEvent)) {
	quarantineObserverMu.Lock()
	quarantineObserver = observer
	quarantineObserverMu.Unlock()
}

func notifyQuarantine(event QuarantineEvent) {
	quarantineObserverMu.RLock()
	observer := quarantineObserver
	quarantineObserverMu.RUnlock()
	if observer != nil {
		observer(event)
	}
}

// QuarantineStats 供已打开 spool 的调用方读取隔离区现状。
func (spool *CaptureSpool) QuarantineStats() (QuarantineStats, error) {
	return spool.wal.quarantineStats()
}

// CaptureQuarantineStats 在不打开 spool 的情况下读取隔离区现状,
// spool 打不开时(正是隔离最可能发生的时候)也要能报出数字。
func CaptureQuarantineStats() (QuarantineStats, error) {
	probe := &segmentWAL{root: appdata.UsageCaptureSpoolRootPath(), secure: true,
		relativeRoot: captureSpoolRelativeRoot()}
	return probe.quarantineStats()
}

func (wal *segmentWAL) quarantineStats() (QuarantineStats, error) {
	total, groups, err := wal.quarantineUsage()
	if err != nil {
		return QuarantineStats{}, err
	}
	stats := QuarantineStats{Groups: int64(len(groups)), Bytes: total}
	for _, group := range groups {
		if group.modified.After(stats.LastAt) {
			stats.LastAt = group.modified
		}
	}
	return stats, nil
}
