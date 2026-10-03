package realtime

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeForeignSegment(t *testing.T, root, name, schema string) {
	t.Helper()
	record, err := encodeCaptureRecord(testEnvelope("foreign", 1))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(schema, record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name), frame, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeForeignState(t *testing.T, root, name, schema string) {
	t.Helper()
	operation, err := json.Marshal(walStateOp{Kind: stateReset})
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(schema+walStateSchema, operation)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name), frame, 0o600); err != nil {
		t.Fatal(err)
	}
}

func quarantineEntries(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, quarantineDirName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// 未知 schema 的 .wal 与 .state 整组挪进隔离区,spool 正常打开并能继续写读。
func TestOpenQuarantinesForeignSchemaGroupAndKeepsWorking(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	writeForeignState(t, root, "00000000000000017456.state", "example.usage.capture/v0")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("open must succeed after quarantining foreign files: %v", err)
	}
	defer spool.Close()
	if err := spool.SubmitDurable(t.Context(), testEnvelope("fresh", 1)); err != nil {
		t.Fatalf("submit after quarantine: %v", err)
	}
	if count := replayCaptureCount(t, spool); count != 1 {
		t.Fatalf("replayed %d records, want 1", count)
	}
	names := quarantineEntries(t, root)
	if len(names) != 3 {
		t.Fatalf("quarantine entries = %v, want 2 files + 1 manifest", names)
	}
	var manifestName string
	for _, name := range names {
		if strings.HasSuffix(name, ".manifest.json") {
			manifestName = name
		}
	}
	if manifestName == "" {
		t.Fatalf("no manifest in %v", names)
	}
	data, err := os.ReadFile(filepath.Join(root, quarantineDirName, manifestName))
	if err != nil {
		t.Fatal(err)
	}
	var manifest quarantineManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Schema != "example.usage.capture/v0" || manifest.Reason != "schema_mismatch" || len(manifest.Files) != 2 {
		t.Fatalf("manifest = %+v", manifest)
	}
}

// 幂等:再打开一次不产生新组。
func TestQuarantineIsIdempotentAcrossOpens(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	first, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	before := quarantineEntries(t, root)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if after := quarantineEntries(t, root); len(after) != len(before) {
		t.Fatalf("quarantine grew on reopen: %v -> %v", before, after)
	}
}

// 兄弟 spool 的 schema 说明根目录放错:必须继续报错,且文件原封不动。
func TestSiblingSchemaStillFailsClosed(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000001.wal", fanoutSchema)
	info, err := os.Stat(filepath.Join(root, "00000000000000000001.wal"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openCaptureSpool(root, SegmentSizeLimit); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("open error = %v, want ErrSchemaMismatch", err)
	}
	after, err := os.Stat(filepath.Join(root, "00000000000000000001.wal"))
	if err != nil || after.Size() != info.Size() {
		t.Fatalf("sibling file must not be touched: %v %v", after, err)
	}
	if names := quarantineEntries(t, root); len(names) != 0 {
		t.Fatalf("sibling file must not be quarantined: %v", names)
	}
}

// 段号与 state 号在隔离后继续单调,新文件不会撞上被隔离文件的编号。
func TestQuarantineKeepsSegmentAndStateNumbersMonotonic(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	writeForeignState(t, root, "00000000000000017456.state", "example.usage.capture/v0")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	if err := spool.SubmitDurable(t.Context(), testEnvelope("fresh", 1)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".wal") && name <= "00000000000000000239.wal" {
			t.Fatalf("new segment %q must sort after the quarantined one", name)
		}
		if strings.HasSuffix(name, walStateSuffix) && name <= "00000000000000017456.state" {
			t.Fatalf("new state %q must sort after the quarantined one", name)
		}
	}
}

// 移动失败时源文件完整保留,打开返回错误。
func TestQuarantineMoveFailureKeepsSourceIntact(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	wal, err := openSegmentWAL(root, captureSchema, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("first open must quarantine the foreign file and succeed: %v", err)
	}
	_ = wal
	// openSegmentWAL 已经隔离了文件,重新造一份并用 hook 拦住移动。
	writeForeignSegment(t, root, "00000000000000000240.wal", "example.usage.capture/v0")
	probe := &segmentWAL{root: root, schema: captureSchema, limit: SegmentSizeLimit,
		maxSegmentSize: oversizedSegmentLimit(SegmentSizeLimit),
		lockPath:       filepath.Join(root, ".spool.lock"),
		moveHook:       func(string, string) error { return errors.New("move refused") }}
	if err := probe.prepareProcessLock(); err != nil {
		t.Fatal(err)
	}
	if err := probe.withProcessLock(probe.quarantineForeignSchemaLocked); err == nil {
		t.Fatal("move failure must surface")
	}
	if _, err := os.Stat(filepath.Join(root, "00000000000000000240.wal")); err != nil {
		t.Fatalf("source must survive: %v", err)
	}
}

// 组内移动中途失败:manifest 在任何移动之前已经落盘,所以已经挪走的文件不会
// 失去归属说明;失败的文件原样留在源目录;修好后重新打开能补完隔离且 spool 恢复正常。
func TestQuarantineGroupPartialMoveFailureRecoversOnReopen(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	writeForeignState(t, root, "00000000000000017456.state", "example.usage.capture/v0")
	probe := &segmentWAL{root: root, schema: captureSchema, limit: SegmentSizeLimit,
		maxSegmentSize: oversizedSegmentLimit(SegmentSizeLimit),
		lockPath:       filepath.Join(root, ".spool.lock")}
	calls := 0
	probe.moveHook = func(source, target string) error {
		calls++
		if calls == 2 {
			return errors.New("move refused")
		}
		if err := os.Link(source, target); err != nil {
			return err
		}
		return os.Remove(source)
	}
	if err := probe.prepareProcessLock(); err != nil {
		t.Fatal(err)
	}
	if err := probe.withProcessLock(probe.quarantineForeignSchemaLocked); err == nil {
		t.Fatal("partial move failure must surface")
	}

	// 第一个文件(.wal,字典序在前,先被处理)已经挪进隔离区;该组 manifest 写在
	// 任何移动之前,所以即使组不完整,manifest 依然列出计划隔离的两个文件。
	names := quarantineEntries(t, root)
	var movedSegment, manifestName string
	for _, name := range names {
		switch {
		case strings.HasSuffix(name, ".manifest.json"):
			manifestName = name
		case strings.HasSuffix(name, "--00000000000000000239.wal"):
			movedSegment = name
		}
	}
	if movedSegment == "" {
		t.Fatalf("first file must already be quarantined: %v", names)
	}
	if manifestName == "" {
		t.Fatalf("manifest must exist even though the group is incomplete: %v", names)
	}
	data, err := os.ReadFile(filepath.Join(root, quarantineDirName, manifestName))
	if err != nil {
		t.Fatal(err)
	}
	var manifest quarantineManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 2 {
		t.Fatalf("manifest must list the whole planned group: %+v", manifest)
	}

	// 第二个文件(.state)移动失败,必须原样留在源目录。
	statePath := filepath.Join(root, "00000000000000017456.state")
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("second file must survive the failed move: %v", err)
	}

	// 去掉 hook 重新打开:剩下的文件被隔离,spool 恢复正常读写。
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("reopen after fixing the hook must succeed: %v", err)
	}
	defer spool.Close()
	if err := spool.SubmitDurable(t.Context(), testEnvelope("fresh", 1)); err != nil {
		t.Fatalf("submit after recovery: %v", err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("second file must be quarantined after reopen: %v", err)
	}
}
