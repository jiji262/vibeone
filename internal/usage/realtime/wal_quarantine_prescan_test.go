package realtime

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// newPrescanProbe 造一个只用来跑预扫的裸 segmentWAL:不打开 spool、不起后台 goroutine,
// 这样内存计量只反映 readFirstFrameSchema 自己的分配。
func newPrescanProbe(t *testing.T, root string) *segmentWAL {
	t.Helper()
	return &segmentWAL{root: root, schema: captureSchema, limit: SegmentSizeLimit,
		maxSegmentSize: oversizedSegmentLimit(SegmentSizeLimit), lockPath: filepath.Join(root, ".spool.lock"),
		quarantineLimit: QuarantineDiskLimit, quarantineGroupLimit: quarantineMaxGroups}
}

// 预扫只需要首帧。按 maxFramePayload(256MiB)开缓冲等于把整个文件读进内存:
// 一个 backlog 满的 spool 每次打开要多读几百 MiB,而 recover() 与 rebuildIndexLocked
// 各跑一遍预扫。判别式是分配字节数——远小于文件大小才算「只读了首帧」。
func TestReadFirstFrameSchemaReadsOnlyTheLeadingFrame(t *testing.T) {
	root := t.TempDir()
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	path := filepath.Join(root, "00000000000000000239.wal")
	const fileSize = 8 << 20
	if err := os.Truncate(path, fileSize); err != nil {
		t.Fatal(err)
	}
	wal := newPrescanProbe(t, root)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	schema, size, err := wal.readFirstFrameSchema(path)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if schema != "example.usage.capture/v0" || size != fileSize {
		t.Fatalf("schema = %q size = %d", schema, size)
	}
	const budget = 1 << 20
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > budget {
		t.Fatalf("first-frame probe allocated %d bytes for a %d byte file, want <= %d",
			allocated, fileSize, budget)
	}
}

// 长度头来自不可信内容:必须同时被 maxFramePayload 和文件实际大小夹住。只按长度头
// 开缓冲的话,一个 8 字节的坏文件就能把预扫放大成 256MiB 分配——而预扫对根目录每个
// .wal/.state 各跑一次,recover() 与 rebuildIndexLocked() 还各跑一遍。
func TestReadFirstFrameSchemaClampsLengthHeaderByFileSize(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "00000000000000000001.wal")
	header := make([]byte, 8)
	binary.BigEndian.PutUint32(header[:4], uint32(maxFramePayload-1))
	if err := os.WriteFile(path, header, 0o600); err != nil {
		t.Fatal(err)
	}
	wal := newPrescanProbe(t, root)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	schema, size, err := wal.readFirstFrameSchema(path)
	runtime.ReadMemStats(&after)
	if err != nil || schema != "" || size != int64(len(header)) {
		t.Fatalf("schema = %q size = %d err = %v", schema, size, err)
	}
	const budget = 1 << 16
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > budget {
		t.Fatalf("an oversized length header made the probe allocate %d bytes for an %d byte file, want <= %d",
			allocated, len(header), budget)
	}
}

// 首帧不合法的三种形态都不算错误:交给既有的坏尾恢复,而不是报成「没有 schema」以外的东西。
func TestReadFirstFrameSchemaTreatsShortAndOversizedFramesAsUnknown(t *testing.T) {
	root := t.TempDir()
	wal := newPrescanProbe(t, root)
	cases := map[string][]byte{
		"empty":      {},
		"short":      {0x00, 0x00},
		"truncated":  {0x00, 0x00, 0x00, 0x08, 0x01},
		"oversized":  {0xff, 0xff, 0xff, 0xff, 0x01, 0x02, 0x03, 0x04},
		"bad-length": {0x7f, 0xff, 0xff, 0xff, 0x00, 0x00, 0x00, 0x00},
	}
	for name, data := range cases {
		path := filepath.Join(root, name+".wal")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		schema, size, err := wal.readFirstFrameSchema(path)
		if err != nil || schema != "" || size != int64(len(data)) {
			t.Fatalf("%s: schema = %q size = %d err = %v", name, schema, size, err)
		}
	}
}
