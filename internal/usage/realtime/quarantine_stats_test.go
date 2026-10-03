package realtime

import (
	"os"
	"path/filepath"
	"testing"
)

// 统计按磁盘现状计算,所以另一个实例做的隔离也能被读到。
func TestQuarantineStatsReadFromDisk(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	writer, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.wal.fsEnsureSubdir(quarantineDirName); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, quarantineDirName, "schema-a--0001.wal"), make([]byte, 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	stats, err := reader.QuarantineStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Groups != 1 || stats.Bytes != 2048 || stats.LastAt.IsZero() {
		t.Fatalf("stats = %+v", stats)
	}
}

// 观察者拿到隔离与淘汰两类事件;未设置时不得 panic。
func TestQuarantineObserverReceivesEvents(t *testing.T) {
	events := make([]QuarantineEvent, 0, 2)
	SetQuarantineObserver(func(event QuarantineEvent) { events = append(events, event) })
	defer SetQuarantineObserver(nil)
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	if len(events) == 0 || events[0].Schema != "example.usage.capture/v0" ||
		events[0].Kind != QuarantineKindQuarantined {
		t.Fatalf("events = %+v", events)
	}
}
