package realtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeQuarantineFiller 在隔离区摆一个占位组。用稀疏文件(写一个字节再 Truncate)撑出
// 名义大小:隔离区的计量走 info.Size(),稀疏文件不占真实磁盘,几十 MiB 的上限才测得起。
func writeQuarantineFiller(t *testing.T, root, name string, size int64, age time.Duration) string {
	t.Helper()
	path := filepath.Join(root, quarantineDirName, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte{0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-age)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	return path
}

// appendGarbageTail 给段尾追加解不出帧的字节,下次打开必然走坏尾隔离。
func appendGarbageTail(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte{0xff, 0x00, 0x01}); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertOwnQuarantineGroup(t *testing.T, wal *segmentWAL, name string) {
	t.Helper()
	_, groups, err := wal.quarantineUsage()
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range groups {
		if group.name != quarantineGroupName(name) {
			continue
		}
		if len(group.files) != 1 || group.files[0] != name {
			t.Fatalf("group %q must hold exactly %q, got %v", group.name, name, group.files)
		}
		return
	}
	t.Fatalf("%q is not grouped under %q: %+v", name, quarantineGroupName(name), groups)
}

func quarantineCorruptArtifacts(t *testing.T, root string) []string {
	t.Helper()
	names := make([]string, 0, 1)
	for _, name := range quarantineEntries(t, root) {
		if strings.Contains(name, ".corrupt") {
			names = append(names, name)
		}
	}
	return names
}

// 淘汰跑完仍超上限时按 spec §4.1 保留数据,但必须留下可见提示 —— 否则「隔离区超额」
// 是一件完全无人察觉的事。realtime 不导入 logger,所以经观察者交给 internal/app 写日志。
func TestEvictQuarantineReportsRetainedWhenStillOverLimit(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.wal.quarantineLimit = 1024
	for index, name := range []string{"schema-old--0001.wal", "schema-keep--0002.wal"} {
		writeQuarantineFiller(t, root, name, 2048, time.Duration(2-index)*time.Hour)
	}
	events := make([]QuarantineEvent, 0, 2)
	SetQuarantineObserver(func(event QuarantineEvent) { events = append(events, event) })
	defer SetQuarantineObserver(nil)
	if err := spool.wal.withProcessLock(func() error {
		return spool.wal.evictQuarantineLocked("schema-keep")
	}); err != nil {
		t.Fatal(err)
	}
	var retained *QuarantineEvent
	for index, event := range events {
		if event.Kind == QuarantineKindRetained {
			retained = &events[index]
		}
	}
	if retained == nil {
		t.Fatalf("a still-over-limit quarantine must be reported, events = %+v", events)
	}
	if retained.Group != "schema-keep" || retained.Bytes != 2048 {
		t.Fatalf("retained event = %+v", *retained)
	}
}

// 隔离区是「可见、可删除」的目录,用户被鼓励直接去动它。单个条目读不动(悬空符号链接、
// 统计与删除之间被删掉、权限受限)只该影响它自己的计量,不能让整个 spool 打不开;
// 但它仍然要进组——读不动就整条跳过的话,它既不计入用量、也永远轮不到淘汰,
// 会变成隔离区里删不掉的常驻残留。
func TestQuarantineUsageKeepsUnreadableEntriesEvictable(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	if err := os.MkdirAll(filepath.Join(root, quarantineDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	dangling := filepath.Join(root, quarantineDirName, "schema-dangling--0001.wal")
	if err := os.Symlink(filepath.Join(root, "no-such-target"), dangling); err != nil {
		t.Fatal(err)
	}
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("an unreadable quarantine entry must not block opening: %v", err)
	}
	defer spool.Close()
	stats, err := spool.QuarantineStats()
	if err != nil {
		t.Fatalf("stats must stay readable: %v", err)
	}
	if stats.Groups != 2 {
		t.Fatalf("stats = %+v, want the foreign-schema group plus the unreadable entry", stats)
	}
	// 读不到元数据的条目 mtime 留零值,排在最前,组数上限收紧后第一个被淘汰。
	spool.wal.quarantineGroupLimit = 1
	if err := spool.wal.withProcessLock(func() error {
		return spool.wal.evictQuarantineLocked("")
	}); err != nil {
		t.Fatalf("eviction must be able to clear an unreadable entry: %v", err)
	}
	// Lstat 而非 Stat:悬空符号链接本身还在,Stat 会跟着链接走并报 ENOENT。
	if _, err := os.Lstat(dangling); !os.IsNotExist(err) {
		t.Fatalf("the unreadable entry must be evictable, not a permanent resident: %v", err)
	}
}

// 组内文件在统计之后被删掉是正常情况(用户自己清理隔离区),淘汰不能因此报错。
func TestEvictQuarantineToleratesAlreadyRemovedFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	if err := spool.wal.fsEnsureSubdir(quarantineDirName); err != nil {
		t.Fatal(err)
	}
	group := quarantineGroup{name: "schema-gone", files: []string{"schema-gone--0001.wal"}, bytes: 4096}
	var removed bool
	if err := spool.wal.withProcessLock(func() error {
		var err error
		removed, err = spool.wal.removeQuarantineGroupLocked(group)
		return err
	}); err != nil {
		t.Fatalf("removing an already-deleted quarantine file must not fail: %v", err)
	}
	if !removed {
		t.Fatal("an already-deleted group counts as removed: its bytes are gone")
	}
}

// 手工构造的 segmentWAL 字面量没有隔离上限(零值),不能因此被伪造出来的容量错误挡住:
// evictQuarantineLocked 早就有 <=0 守卫,坏尾隔离的预算检查必须对称。
func TestQuarantineTailWithoutConfiguredLimitSkipsCapacityCheck(t *testing.T) {
	root := t.TempDir()
	wal := &segmentWAL{root: root, schema: captureSchema, limit: SegmentSizeLimit,
		maxSegmentSize: oversizedSegmentLimit(SegmentSizeLimit), lockPath: filepath.Join(root, ".spool.lock"),
		diskBudget: testSpoolBudget(SegmentSizeLimit), identify: captureRecordKey}
	if err := wal.prepareProcessLock(); err != nil {
		t.Fatal(err)
	}
	writeMixedSegment(t, root, "00000000000000000001.wal")
	if err := wal.withProcessLock(wal.rebuildIndexLocked); err != nil {
		t.Fatalf("zero quarantine limit must not fabricate a capacity error: %v", err)
	}
	if artifacts := quarantineCorruptArtifacts(t, root); len(artifacts) != 1 {
		t.Fatalf("foreign tail must be quarantined, got %v", artifacts)
	}
}

// 坏尾隔离必须自己触发淘汰。.corrupt 只进不出的话,隔离区一旦填满,quarantineTail
// 就会一直返回 Reclaimable=false 的容量错误 —— 对 capture 即「不可恢复」,spool 从此
// 永远打不开,重启也不自愈,正好与本功能「隔离掉坏数据让 spool 继续可用」相反。
func TestCorruptTailQuarantineEvictsOldGroupsAndKeepsSpoolUsable(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(t.Context(), testEnvelope("valid", 1)); err != nil {
		t.Fatal(err)
	}
	paths, err := spool.wal.segmentPaths()
	if err != nil || len(paths) != 1 {
		t.Fatalf("segment paths = %v (%v)", paths, err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	appendGarbageTail(t, paths[0])

	// 隔离区撑到 144MiB > QuarantineDiskLimit(128MiB),三组各自成组、mtime 由旧到新。
	const filler = 48 << 20
	oldest := writeQuarantineFiller(t, root, "schema-old--0001.wal", filler, 3*time.Hour)
	middle := writeQuarantineFiller(t, root, "schema-mid--0002.wal", filler, 2*time.Hour)
	newest := writeQuarantineFiller(t, root, "schema-new--0003.wal", filler, time.Hour)

	reopened, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("full quarantine must not make the spool unopenable: %v", err)
	}
	defer reopened.Close()
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Fatalf("oldest quarantine group must be evicted: %v", err)
	}
	for _, path := range []string{middle, newest} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("newer quarantine group must survive: %v", err)
		}
	}
	artifacts := quarantineCorruptArtifacts(t, root)
	if len(artifacts) != 1 {
		t.Fatalf("this run's corrupt tail must survive eviction, got %v", artifacts)
	}
	// 坏尾产物必须自成一组:淘汰时「本次刚产生的组不删」的 keep 就是按这个组名传的,
	// 组名折叠一旦改掉,keep 会对不上,新隔离的字节会在下一次淘汰里被自己删掉。
	assertOwnQuarantineGroup(t, reopened.wal, artifacts[0])
	if err := reopened.SubmitDurable(t.Context(), testEnvelope("after", 2)); err != nil {
		t.Fatalf("spool must still accept writes: %v", err)
	}
	if count := replayCaptureCount(t, reopened); count != 2 {
		t.Fatalf("replayed %d records, want the valid prefix plus the new one", count)
	}
}
