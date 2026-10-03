package realtime

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// quarantineManifest 描述"这一组计划隔离的文件",在移动任何文件之前就落盘:
// 隔离是逐个文件的 rename,不是一次性事务,中途失败或崩溃时已经挪走的文件
// 不会失去归属说明——代价是 Files 可能列出还没来得及挪进隔离区、仍留在
// 源目录的文件。不记录帧数:统计帧数要读完整文件,会把打开变成 O(数据量)。
type quarantineManifest struct {
	// Reason 是触发隔离的原因,目前固定为 "schema_mismatch";不代表 Files
	// 里的每一项都已经在磁盘上完成移动,只代表"计划隔离"。
	Reason        string                   `json:"reason"`
	Schema        string                   `json:"schema"`
	QuarantinedAt time.Time                `json:"quarantinedAt"`
	Files         []quarantineManifestFile `json:"files"`
}

type quarantineManifestFile struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

type foreignFile struct {
	path   string
	schema string
	size   int64
}

// quarantineForeignSchemaLocked 把首帧 schema 既不属于本 spool、也不属于兄弟 spool 的
// .wal/.state 整组挪进隔离区。必须在持 .spool.lock 时调用,每次重新 ReadDir,因而幂等。
// manifest 先于任何移动落盘:组内移动是逐个进行的,中途失败或崩溃时,已经挪走的
// 文件也一定有 manifest 说明自己属于哪一组、原本计划隔离哪些文件。
func (wal *segmentWAL) quarantineForeignSchemaLocked() error {
	foreign, err := wal.collectForeignFilesLocked()
	if err != nil || len(foreign) == 0 {
		return err
	}
	group := "schema-" + uuid.NewString()
	if err := wal.fsEnsureSubdir(quarantineDirName); err != nil {
		return err
	}
	manifest := buildQuarantineManifest(foreign)
	if err := wal.writeQuarantineManifest(group, manifest); err != nil {
		return err
	}
	for _, file := range foreign {
		name := filepath.Base(file.path)
		wal.noteSegmentNumber(file.path)
		wal.noteStateNumber(file.path)
		target := filepath.Join(wal.root, quarantineDirName, group+"--"+name)
		if err := wal.fsPublishNoReplace(file.path, target); err != nil {
			return fmt.Errorf("quarantine %s: %w", name, err)
		}
	}
	wal.quarantinePendingRotation = true
	if err := wal.fsSyncSubdir(quarantineDirName); err != nil {
		return err
	}
	if err := wal.fsSyncRoot(); err != nil {
		return err
	}
	notifyQuarantine(QuarantineEvent{Spool: wal.eventSpoolName(), Group: group, Schema: manifest.Schema,
		Files: len(manifest.Files), Kind: QuarantineKindQuarantined})
	return wal.evictQuarantineLocked(group)
}

// buildQuarantineManifest 记录"计划隔离哪些文件",在任何文件被移动之前调用。
func buildQuarantineManifest(foreign []foreignFile) quarantineManifest {
	manifest := quarantineManifest{Reason: "schema_mismatch", Schema: foreign[0].schema,
		QuarantinedAt: time.Now().UTC()}
	for _, file := range foreign {
		manifest.Files = append(manifest.Files, quarantineManifestFile{
			Name: filepath.Base(file.path), Bytes: file.size})
	}
	return manifest
}

// collectForeignFilesLocked 只读每个候选文件的首帧。命中兄弟 schema 说明根目录放错,
// 继续 fail-closed;首帧不合法(坏尾/截断)交给既有的坏尾恢复,不在这里处理。
func (wal *segmentWAL) collectForeignFilesLocked() ([]foreignFile, error) {
	entries, err := wal.fsReadDir()
	if err != nil {
		return nil, err
	}
	siblings := siblingSchemaSet(wal.schema)
	foreign := make([]foreignFile, 0)
	for _, entry := range entries {
		expected, ok := expectedSchemaFor(wal.schema, entry)
		if !ok {
			continue
		}
		path := filepath.Join(wal.root, entry.Name())
		schema, size, err := wal.readFirstFrameSchema(path)
		if err != nil {
			return nil, err
		}
		if schema == "" || schema == expected {
			continue
		}
		if _, sibling := siblings[schema]; sibling {
			return nil, fmt.Errorf("%w: %s declares %q", ErrSchemaMismatch, entry.Name(), schema)
		}
		foreign = append(foreign, foreignFile{path: path, schema: schema, size: size})
	}
	return foreign, nil
}

// expectedSchemaFor 给出该文件应有的 schema:段用 wal.schema,state 用它加 /state-v1。
func expectedSchemaFor(schema string, entry os.DirEntry) (string, bool) {
	if entry.IsDir() {
		return "", false
	}
	switch {
	case strings.HasSuffix(entry.Name(), ".wal"):
		return schema, true
	case strings.HasSuffix(entry.Name(), walStateSuffix):
		return schema + walStateSchema, true
	}
	return "", false
}

// readFirstFrameSchema 只读首帧所需的前缀字节,避免把整个段读进内存。
// 文件太短(EOF/ErrUnexpectedEOF)不算错误——那是坏尾恢复的范畴,不是 schema 问题;
// 其他 IO 错误必须向上冒泡,不能被当成"这文件没有 schema"悄悄放过。
func (wal *segmentWAL) readFirstFrameSchema(path string) (string, int64, error) {
	file, err := wal.fsOpen(path, os.O_RDONLY, 0)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	head, err := readFirstFrame(file, info.Size())
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return "", info.Size(), nil
		}
		return "", 0, err
	}
	schema, ok := firstFrameSchema(head)
	if !ok {
		return "", info.Size(), nil
	}
	return schema, info.Size(), nil
}

// readFirstFrame 先读 4 字节长度头,再按 length+4(载荷 + CRC)补齐,只拿首帧那几百字节。
// 不能按 maxFramePayload 开缓冲:那是 256MiB,等于「小于 256MiB 的文件一律整份读进内存」。
//
// 长度头来自不可信内容,分配前必须同时被 maxFramePayload 与**文件实际大小**夹住:
// 只夹上界的话,一个 8 字节的坏文件也能让预扫分配 256MiB——而预扫对根目录里每个
// .wal/.state 各跑一次,recover() 与 rebuildIndexLocked() 还各跑一遍。帧超出文件实际
// 大小即「不是有效首帧」,与文件太短同归 ErrUnexpectedEOF,由调用方按「这文件没有
// schema」处理;这与改前整文件读 + firstFrameSchema 的 `4+length+4 > len(data)` 判据等价。
func readFirstFrame(file *os.File, size int64) ([]byte, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(file, header); err != nil {
		return nil, err
	}
	length := int64(binary.BigEndian.Uint32(header))
	if length > maxFramePayload || int64(walFrameOverhead)+length > size {
		return nil, io.ErrUnexpectedEOF
	}
	frame := make([]byte, int64(walFrameOverhead)+length)
	copy(frame, header)
	if _, err := io.ReadFull(file, frame[4:]); err != nil {
		return nil, err
	}
	return frame, nil
}

// eventSpoolName 给事件一个可读的 spool 名:recover() 阶段 spoolKind 还没赋值(它由
// initialize 设置),这时退回 schema,免得日志里出现空名字。
func (wal *segmentWAL) eventSpoolName() string {
	if wal.spoolKind != "" {
		return wal.spoolKind
	}
	return wal.schema
}

func (wal *segmentWAL) writeQuarantineManifest(group string, manifest quarantineManifest) error {
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	file, temp, err := wal.fsCreateTemp(quarantineDirName, group+".manifest")
	if err != nil {
		return err
	}
	if err := writeFull(file, data); err != nil {
		return wal.rollbackQuarantineTemp(temp, file, err)
	}
	if err := syncClose(file); err != nil {
		return wal.rollbackQuarantineTemp(temp, nil, err)
	}
	final := filepath.Join(wal.root, quarantineDirName, group+".manifest.json")
	return wal.fsFinalize(temp, final)
}
