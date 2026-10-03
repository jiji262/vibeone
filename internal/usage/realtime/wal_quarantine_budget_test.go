package realtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 隔离区字节不计入 spool 磁盘占用,否则它会挤掉采集准入额度且不可回收。
func TestQuarantineBytesAreExcludedFromDiskUsage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	before, err := spool.wal.computeDiskUsage()
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.wal.fsEnsureSubdir(quarantineDirName); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 4096)
	if err := os.WriteFile(filepath.Join(root, quarantineDirName, "schema-x--0001.wal"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := spool.wal.computeDiskUsage()
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("disk usage changed after quarantine write: %d -> %d", before, after)
	}
}

// 超出上限时按组淘汰最旧的,本次新建的组永不删除。
func TestEvictQuarantineDropsOldestGroupAndKeepsNewest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.wal.quarantineLimit = 8192
	if err := spool.wal.fsEnsureSubdir(quarantineDirName); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, quarantineDirName)
	for index, name := range []string{"schema-old--0001.wal", "schema-mid--0002.wal", "schema-new--0003.wal"} {
		if err := os.WriteFile(filepath.Join(directory, name), make([]byte, 4096), 0o600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().Add(time.Duration(index-3) * time.Hour)
		if err := os.Chtimes(filepath.Join(directory, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.wal.withProcessLock(func() error { return spool.wal.evictQuarantineLocked("schema-new") }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, "schema-old--0001.wal")); !os.IsNotExist(err) {
		t.Fatalf("oldest group must be evicted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "schema-new--0003.wal")); err != nil {
		t.Fatalf("newest group must survive: %v", err)
	}
}

// 组数超过上限时同样淘汰,且单组超限时保留该组(删了等于刚挪走就丢)。
func TestEvictQuarantineRespectsGroupCountAndKeepsOversizedNewGroup(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.wal.quarantineLimit = 1024
	spool.wal.quarantineGroupLimit = 2
	if err := spool.wal.fsEnsureSubdir(quarantineDirName); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, quarantineDirName)
	for index, name := range []string{"schema-a--0001.wal", "schema-b--0002.wal", "schema-c--0003.wal"} {
		if err := os.WriteFile(filepath.Join(directory, name), make([]byte, 2048), 0o600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().Add(time.Duration(index-3) * time.Hour)
		if err := os.Chtimes(filepath.Join(directory, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.wal.withProcessLock(func() error { return spool.wal.evictQuarantineLocked("schema-c") }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, "schema-c--0003.wal")); err != nil {
		t.Fatalf("kept group must survive even when it alone exceeds the limit: %v", err)
	}
	total, groups, err := spool.wal.quarantineUsage()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || total != 2048 {
		t.Fatalf("usage = %d bytes in %d groups", total, len(groups))
	}
}
