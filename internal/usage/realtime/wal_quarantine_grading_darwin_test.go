//go:build darwin

package realtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// 隔离区超额是「保留数据 + 告警」的软状态(spec §4.1),写入前的 reserveQuarantineBudget
// 必须与写入后的淘汰给出同一结论。它若在「腾不出空间」时返回容量错误,对 capture 就是
// Irrecoverable:坏尾隔离跑在 fsTruncate 之前,坏尾永远清不掉,spool 从此打不开且重启不自愈。
// 用 chflags uchg 造出「目录可写、文件删不动」——目录只读的话产物写入本身就会失败,证不了这件事。
func TestUnshrinkableQuarantineStillOpensAndQuarantinesCorruptTail(t *testing.T) {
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

	// 144MiB > QuarantineDiskLimit(128MiB),且三组全都删不动。
	const filler = 48 << 20
	for index, name := range []string{"schema-a--0001.wal", "schema-b--0001.wal", "schema-c--0001.wal"} {
		stuck := writeQuarantineFiller(t, root, name, filler, time.Duration(3-index)*time.Hour)
		if err := unix.Chflags(stuck, unix.UF_IMMUTABLE); err != nil {
			t.Skipf("无法置不可删除标记: %v", err)
		}
		t.Cleanup(func() { _ = unix.Chflags(stuck, 0) })
	}

	reopened, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatalf("an unshrinkable quarantine must not make the spool unopenable: %v", err)
	}
	defer reopened.Close()
	if artifacts := quarantineCorruptArtifacts(t, root); len(artifacts) != 1 {
		t.Fatalf("the corrupt tail must still be quarantined, got %v", artifacts)
	}
	if err := reopened.SubmitDurable(t.Context(), testEnvelope("after", 2)); err != nil {
		t.Fatalf("spool must still accept writes: %v", err)
	}
}

// 被拒的组可能已经删掉了前几个文件才撞上拒绝。此时内存里的 total 还算着已经不存在的字节,
// 拿这本虚高的账继续淘汰,会多删一个本该留下的、更新的组,收尾还会写一条假的「仍超上限」告警。
func TestBlockedEvictionRecomputesUsageBeforeDeletingNewerGroups(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.wal.quarantineLimit = 4096
	// 旧组两个文件:先删掉的 8192B 让占用立刻回到上限以内,第二个删不动。
	writeQuarantineFiller(t, root, "schema-old--0001.wal", 8192, 3*time.Hour)
	stuck := writeQuarantineFiller(t, root, "schema-old--0002.wal", 2048, 3*time.Hour)
	newer := writeQuarantineFiller(t, root, "schema-new--0001.wal", 100, time.Hour)
	if err := unix.Chflags(stuck, unix.UF_IMMUTABLE); err != nil {
		t.Skipf("无法置不可删除标记: %v", err)
	}
	t.Cleanup(func() { _ = unix.Chflags(stuck, 0) })

	var evictErr error
	events := collectQuarantineEvents(t, func() {
		evictErr = spool.wal.withProcessLock(func() error { return spool.wal.evictQuarantineLocked("") })
	})
	if evictErr != nil {
		t.Fatalf("a partially blocked group must degrade, not fail: %v", evictErr)
	}
	if _, err := os.Lstat(newer); err != nil {
		t.Fatalf("stale accounting evicted a newer group that should have survived: %v", err)
	}
	// 删掉 8192B 之后真实占用是 2148B,已在 4096B 上限以内——此时报「仍超上限」就是假告警。
	if hasQuarantineKind(events, QuarantineKindRetained) {
		t.Fatalf("quarantine is back under the limit, a retained warning would be false: %+v", events)
	}
}
