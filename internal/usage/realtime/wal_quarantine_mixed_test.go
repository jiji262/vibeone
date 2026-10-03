package realtime

import (
	"os"
	"path/filepath"
	"testing"
)

// 首帧是本 schema、尾部混入外来帧:有效前缀必须保留,尾部走坏尾隔离。
func TestMixedSegmentKeepsValidPrefixAndQuarantinesTail(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(t.Context(), testEnvelope("valid", 1)); err != nil {
		t.Fatal(err)
	}
	paths, err := spool.wal.segmentPaths()
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("want exactly one segment, got %d", len(paths))
	}
	segment := paths[0]
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	record, err := encodeCaptureRecord(testEnvelope("foreign", 2))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame("example.usage.capture/v0", record)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(segment, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(frame); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("mixed segment must open: %v", err)
	}
	defer reopened.Close()
	if count := replayCaptureCount(t, reopened); count != 1 {
		t.Fatalf("replayed %d records, want the valid prefix only", count)
	}
	if names := quarantineEntries(t, root); len(names) == 0 {
		t.Fatal("foreign tail must be quarantined")
	}
}

// newMixedProbe 造一个不经 CaptureSpool 的裸 segmentWAL:不启动后台压缩 goroutine,
// 让下面两条测试能在同一个 wal 实例上确定性地连续调用 rebuildIndexLocked 两次。
func newMixedProbe(t *testing.T, root string) *segmentWAL {
	t.Helper()
	wal := &segmentWAL{root: root, schema: captureSchema, limit: SegmentSizeLimit,
		maxSegmentSize: oversizedSegmentLimit(SegmentSizeLimit), lockPath: filepath.Join(root, ".spool.lock"),
		quarantineLimit: QuarantineDiskLimit, quarantineGroupLimit: quarantineMaxGroups,
		diskBudget: testSpoolBudget(SegmentSizeLimit), identify: captureRecordKey}
	if err := wal.prepareProcessLock(); err != nil {
		t.Fatal(err)
	}
	return wal
}

// writeMixedSegment 直接在磁盘上摆一个"首帧本 schema、尾部混入外来帧"的段,
// 给低层 rebuildIndexLocked 探针用,跳过 CaptureSpool/SubmitDurable。
func writeMixedSegment(t *testing.T, root, name string) {
	t.Helper()
	validRecord, err := encodeCaptureRecord(testEnvelope("valid", 1))
	if err != nil {
		t.Fatal(err)
	}
	validFrame, err := encodeFrame(captureSchema, validRecord)
	if err != nil {
		t.Fatal(err)
	}
	foreignRecord, err := encodeCaptureRecord(testEnvelope("foreign", 2))
	if err != nil {
		t.Fatal(err)
	}
	foreignFrame, err := encodeFrame("example.usage.capture/v0", foreignRecord)
	if err != nil {
		t.Fatal(err)
	}
	data := append(append([]byte{}, validFrame...), foreignFrame...)
	if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// 混合段的隔离必须真正触发一次 canonical 轮转,而不只是置位一个从没被消费的标记:
// 轮转前 selectActiveStateLocked 先建出的 00000000000000000001.state 必须被换掉。
func TestMixedSegmentQuarantineForcesCanonicalStateRotation(t *testing.T) {
	root := t.TempDir()
	wal := newMixedProbe(t, root)
	writeMixedSegment(t, root, "00000000000000000001.wal")

	if err := wal.withProcessLock(wal.rebuildIndexLocked); err != nil {
		t.Fatalf("rebuild must quarantine the foreign tail and succeed: %v", err)
	}
	// 标志由强制轮转消费:rebuild 结束时必须已清零,否则要么没轮转、要么轮转没消费它。
	if wal.quarantinePendingRotation {
		t.Fatal("rebuild must consume the pending-rotation flag by actually rotating")
	}
	statePaths, err := wal.statePaths()
	if err != nil {
		t.Fatal(err)
	}
	if len(statePaths) != 1 {
		t.Fatalf("want exactly one canonical state file after rotation, got %d: %v", len(statePaths), statePaths)
	}
	// 全新 probe 的 nextState 从 0 起步,selectActiveStateLocked 在轮转之前
	// 一定先经 createStateFileLocked 建出 ...0001.state;它还留在磁盘上或
	// 仍是当前活跃文件,说明强制轮转根本没发生。
	preRotation := filepath.Join(root, "00000000000000000001.state")
	if statePaths[0] == preRotation {
		t.Fatalf("forced rotation must replace the pre-rotation state file, still have %q", statePaths[0])
	}
	if _, err := os.Stat(preRotation); !os.IsNotExist(err) {
		t.Fatalf("pre-rotation state file must be removed after forced rotation, stat err = %v", err)
	}
}

// 一次隔离触发的强制轮转不能在没有新隔离发生的后续 rebuild 里重演:
// quarantinePendingRotation 一经轮转消费就必须清零,不能带着上一次调用的残留——
// 真实场景是 refreshIndexLocked 在 canonical 加载失败时经 reloadIndexLocked
// 回退到 rebuildIndexLocked,在同一个 wal 实例上重复调用。
func TestRebuildIndexDoesNotForceRotationWithoutFreshQuarantine(t *testing.T) {
	root := t.TempDir()
	wal := newMixedProbe(t, root)
	writeMixedSegment(t, root, "00000000000000000001.wal")

	if err := wal.withProcessLock(wal.rebuildIndexLocked); err != nil {
		t.Fatalf("first rebuild must quarantine the foreign tail and succeed: %v", err)
	}
	assertCanonicalStateRotated(t, wal, root)
	if wal.quarantinePendingRotation {
		t.Fatal("first rebuild must consume the pending-rotation flag")
	}
	statePathAfterFirstRebuild := wal.statePath

	if err := wal.withProcessLock(wal.rebuildIndexLocked); err != nil {
		t.Fatalf("second rebuild with nothing left to quarantine must succeed: %v", err)
	}
	if wal.quarantinePendingRotation {
		t.Fatal("second rebuild must not report a quarantine when nothing new happened this run")
	}
	if wal.statePath != statePathAfterFirstRebuild {
		t.Fatalf("second rebuild rotated state again without a fresh quarantine: got %q, want unchanged %q",
			wal.statePath, statePathAfterFirstRebuild)
	}
}
