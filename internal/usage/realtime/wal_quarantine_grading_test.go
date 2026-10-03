package realtime

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// collectQuarantineEvents 把本次调用期间的隔离事件收下来。观察者是包级单值,
// 测试用完必须还原,否则会漏给后续用例。
func collectQuarantineEvents(t *testing.T, run func()) []QuarantineEvent {
	t.Helper()
	events := make([]QuarantineEvent, 0, 4)
	SetQuarantineObserver(func(event QuarantineEvent) { events = append(events, event) })
	defer SetQuarantineObserver(nil)
	run()
	return events
}

// 坏尾隔离「写完之后」的那次淘汰必须自己有覆盖。写入前的 reserveQuarantineBudget 只看
// 字节、不看组数,所以「组数超限」是唯一只能由写入后淘汰压回去的路径——按字节撑爆隔离区
// 写的用例,即使删掉 quarantineTail 末尾那次 evictQuarantineLocked 也照样绿。
func TestCorruptTailQuarantineEvictsByGroupCountAfterWriting(t *testing.T) {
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

	// 组数正好压在上限上,总字节离 128MiB 上限极远:写入前的预算检查一定不会淘汰。
	oldest := writeQuarantineFiller(t, root, "schema-000--0001.wal", 512,
		time.Duration(quarantineMaxGroups)*time.Hour)
	for index := 1; index < quarantineMaxGroups; index++ {
		writeQuarantineFiller(t, root, fmt.Sprintf("schema-%03d--0001.wal", index), 512,
			time.Duration(quarantineMaxGroups-index)*time.Hour)
	}

	reopened, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("a group-count-full quarantine must not make the spool unopenable: %v", err)
	}
	defer reopened.Close()
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Fatalf("the oldest group must be evicted to make room for this run's corrupt tail: %v", err)
	}
	_, groups, err := reopened.wal.quarantineUsage()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) > quarantineMaxGroups {
		t.Fatalf("quarantine holds %d groups, want <= %d", len(groups), quarantineMaxGroups)
	}
	if artifacts := quarantineCorruptArtifacts(t, root); len(artifacts) != 1 {
		t.Fatalf("this run's corrupt tail must survive eviction, got %v", artifacts)
	}
}

// 隔离区被设成只读(EPERM/EACCES)是本地状态,不是 WAL 故障:淘汰删不动应当降级——
// 发 blocked 事件让 internal/app 写告警、跳过这一组继续,而不是把 spool 判成打不开。
// 这正是隔离功能要防的局面:坏数据已经挪走了,却因为清不掉旧隔离而整个采集起不来。
func TestEvictQuarantineDegradesWhenRemovalIsDenied(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.wal.quarantineLimit = 1024
	filler := writeQuarantineFiller(t, root, "schema-old--0001.wal", 2048, 2*time.Hour)
	readOnlyDir(t, filepath.Join(root, quarantineDirName))

	var evictErr error
	events := collectQuarantineEvents(t, func() {
		evictErr = spool.wal.withProcessLock(func() error { return spool.wal.evictQuarantineLocked("") })
	})
	if evictErr != nil {
		t.Fatalf("a permission-denied eviction must degrade, not fail: %v", evictErr)
	}
	if _, err := os.Lstat(filler); os.IsNotExist(err) {
		t.Skip("removal succeeded despite a read-only quarantine dir — running as root")
	}
	if !hasQuarantineKind(events, QuarantineKindBlocked) {
		t.Fatalf("a denied eviction must surface a blocked event: %+v", events)
	}
	// 数据还在、还超上限,所以 retained 告警同样要发:两条告警描述的是同一次「留下了」。
	if !hasQuarantineKind(events, QuarantineKindRetained) {
		t.Fatalf("a blocked eviction leaves the quarantine over limit: %+v", events)
	}
}

// 生产只走 secure 分支(OpenCaptureSpool 不接受 root 覆盖),而它的删除原语与 os.Remove
// 行为不同:SecureRemove 要用 O_RDWR 打开 regular file 来钉住 inode,对悬空符号链接返回
// ELOOP、对 fifo/socket 返回「不是 regular file」。隔离区是用户可见、鼓励手动清理的目录,
// 这类残留必然出现,所以「残留可被淘汰删掉」只有在 secure 分支上钉住才算数——用
// openCaptureSpool(非 secure,os.Remove 删链接毫无问题)写的用例证明不了它。
func TestSecureEvictionDeletesNonRegularQuarantineResidue(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	root := appdata.UsageCaptureSpoolRootPath()
	if err := os.MkdirAll(filepath.Join(root, quarantineDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(root, quarantineDirName, "schema-dangling--0001.wal")
	if err := os.Symlink(filepath.Join(root, "no-such-target"), dangling); err != nil {
		t.Fatal(err)
	}
	writeQuarantineFiller(t, root, "schema-real--0001.wal", 512, time.Hour)

	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatalf("non-regular quarantine residue must not block a secure open: %v", err)
	}
	defer spool.Close()
	spool.wal.quarantineGroupLimit = 1
	if err := spool.wal.withProcessLock(func() error {
		return spool.wal.evictQuarantineLocked("")
	}); err != nil {
		t.Fatalf("secure eviction must be able to unlink non-regular residue: %v", err)
	}
	if _, err := os.Lstat(dangling); !os.IsNotExist(err) {
		t.Fatalf("the dangling symlink must be evicted, not left as permanent residue: %v", err)
	}
}

// readOnlyDir 去掉目录的写位,让其中的 unlink 返回 EACCES;收尾无条件还原,
// 否则 t.TempDir 自己的清理也会因为删不掉而失败。
func readOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

func hasQuarantineKind(events []QuarantineEvent, kind string) bool {
	for _, event := range events {
		if event.Kind == kind {
			return true
		}
	}
	return false
}
