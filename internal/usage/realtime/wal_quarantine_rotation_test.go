package realtime

import (
	"os"
	"path/filepath"
	"testing"
)

// assertCanonicalStateRotated 断言强制轮转真的发生过:轮转前 selectActiveStateLocked
// 一定先建出 ...0001.state,它既不能还是当前文件,也不能留在磁盘上。
func assertCanonicalStateRotated(t *testing.T, wal *segmentWAL, root string) {
	t.Helper()
	statePaths, err := wal.statePaths()
	if err != nil {
		t.Fatal(err)
	}
	if len(statePaths) != 1 {
		t.Fatalf("want exactly one canonical state file, got %d: %v", len(statePaths), statePaths)
	}
	preRotation := filepath.Join(root, "00000000000000000001.state")
	if statePaths[0] == preRotation {
		t.Fatalf("forced rotation must replace the pre-rotation state file, still have %q", statePaths[0])
	}
	if _, err := os.Stat(preRotation); !os.IsNotExist(err) {
		t.Fatalf("pre-rotation state file must be removed, stat err = %v", err)
	}
}

// 整文件外来 schema 隔离是本功能的主场景,它发生在 recover() 里 —— 早于 initialize()
// 调用的 rebuildIndexLocked。隔离标志的生命周期必须覆盖「本次打开」,否则 rebuild 入口
// 的复位会把 recover() 的置位吃掉,spec §4.1 的「隔离后强制轮转 state」在主路径上是死的
// (悬空 put 清不掉)。这条测试走真实的 openCaptureSpool,不直调 rebuildIndexLocked。
func TestForeignSchemaQuarantineOnOpenForcesCanonicalStateRotation(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("open must quarantine the foreign segment and succeed: %v", err)
	}
	defer spool.Close()
	assertCanonicalStateRotated(t, spool.wal, root)
	if err := spool.SubmitDurable(t.Context(), testEnvelope("fresh", 1)); err != nil {
		t.Fatalf("submit after forced rotation: %v", err)
	}
	if count := replayCaptureCount(t, spool); count != 1 {
		t.Fatalf("replayed %d records, want 1", count)
	}
}
