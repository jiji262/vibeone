# WAL 外来 schema 隔离与用量捕获降级启动 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 capture / fanout spool 在遇到未知 schema 的 `.wal` / `.state` 时把它们整组挪进有界隔离区并继续工作，同时让 capture spool 打不开时用量运行时降级启动而不是整体不可用。

**Architecture:** 在 `internal/usage/realtime` 的两个持进程锁入口（`recover()` 与 `rebuildIndexLocked()`）前置一次「首帧 schema 预扫」：首帧属于兄弟 spool 就仍然报 `ErrSchemaMismatch`（防目录放错），属于其他未知 schema 就整文件 rename 进 `quarantine/`，并把隔离区从 spool 磁盘预算里剔除、单独设上限与淘汰。消费端 `RealtimeHook.Start` 打不开 spool 时改为记录健康状态并后台重试，不再拖垮整个用量运行时。

**Tech Stack:** Go 1.26（标准库 + `github.com/google/uuid`）；`internal/appdata` 的 secure 原子操作（`PublishUsageAtomicNoReplace` / `SecureRemove` / `SecureReadDir` / `EnsureUsageSubdir`）；测试用 `internal/testhome`。

**Spec:** `docs/superpowers/specs/2026-09-17-wal-foreign-schema-quarantine-design.md`

## Global Constraints

- 判据只能用当前代码里的 schema 常量，**实现产物（代码 / 注释 / 日志 / 文档）里不得出现任何旧品牌名**。
- 隔离只挪不删：整文件 rename，不复制、不截断源文件；只有超出隔离区上限时才按最旧整组删除。
- 隔离必须在持 `.spool.lock` 时执行，且幂等、可崩溃重入；每次判定都重新 `fsReadDir`。
- 打开路径不得做与数据量成正比的工作（common-mistakes「启动维护不得阻塞 Open」）：预扫只读每个文件的首帧，移动是 rename。
- `internal/usage/realtime` 与 `internal/usage/runtime` **不导入 `internal/logger`**（现状如此）；日志一律在 `internal/app` 侧打，带 cause。
- 编码上限：函数 ≤50 行、文件 ≤300 行、嵌套 ≤3、位置参数 ≤3；注释简体中文、半角逗号、说明「为什么」。
- 新增测试包必须有 `TestMain` 调用 `testhome.Main(m)`；env-gated 探针用 `testhome.RealHome(t, env, reason)` 且只能 `-run '^TestX$'` 单独运行。
- 不 commit（工作区有用户未提交改动）；每个任务结束跑该包测试，全部任务结束跑一次完整验证基线。
- 常量：`SegmentSizeLimit = 16<<20`、`CaptureSpoolDiskBudget = 288<<20`、`WALMutationReserve = 32<<20`、capture 的 `maxSegmentSize = 128MiB`、`quarantineReserve() = 128MiB`（**这是 state 物理上限，不是隔离区配额，不要复用**）。本计划新增 `QuarantineDiskLimit = 128<<20` 与 `quarantineMaxGroups = 16`。

---

## 文件结构

| 文件 | 责任 |
|---|---|
| `internal/usage/realtime/wal_schema_registry.go`（新建） | 已知 schema 注册表、兄弟集合判定、首帧 schema 探测 |
| `internal/usage/realtime/wal_quarantine_schema.go`（新建） | 外来文件预扫、成组移动、manifest、淘汰、统计 |
| `internal/usage/realtime/wal_fs.go`（改） | 新增 `fsPublishNoReplace` / `fsReadSubdir` 两个 fs 包装 |
| `internal/usage/realtime/wal.go`（改） | 隔离常量、`moveHook` 注入字段、包级隔离事件观察者 |
| `internal/usage/realtime/wal_segment.go`（改） | `recover()` 前置预扫；混合段尾部不再豁免 `ErrSchemaMismatch`；坏尾隔离预算改对照隔离上限 |
| `internal/usage/realtime/wal_index.go`（改） | `rebuildIndexLocked()` 前置预扫；state 混合帧不再豁免 `ErrSchemaMismatch` |
| `internal/usage/realtime/wal_recovery.go`（改） | `computeDiskUsage` 跳过 `quarantine/` |
| `internal/usage/realtime/capture_spool.go`（改） | 包级 `CaptureQuarantineStats()` |
| `internal/usage/runtime/realtime_hook.go`（改） | 降级启动、可注入退避、隔离统计刷新 |
| `internal/usage/runtime/otel_hook.go`（改） | 三个新健康 setter |
| `internal/usage/runtime/relay_realtime_hook.go`（改） | `RelayCaptureStartFailureCode` |
| `internal/usage/types.go`（改） | `AgentHealth` 三个数值字段 |
| `internal/app/usage_desktop.go`、`usage_desktop_resources.go`、`runner_usage.go`、`runner.go`、`usage_agent.go`（改） | health 提前创建、投影新字段、日志带 cause、隔离事件日志 |

---

### Task 1: schema 注册表与兄弟判定

**Files:**
- Create: `internal/usage/realtime/wal_schema_registry.go`
- Create: `internal/usage/realtime/wal_schema_registry_test.go`

**Interfaces:**
- Produces: `func knownWALSchemas() []string`；`func siblingSchemaSet(expected string) map[string]struct{}`；`func firstFrameSchema(data []byte) (string, bool)`

- [ ] **Step 1: 写失败测试**

```go
package realtime

import "testing"

// 兄弟 spool 的 schema(含 state 变体)必须被认出来:那是「目录放错」,不是「未知版本」。
func TestSiblingSchemaSetCoversStateVariants(t *testing.T) {
	siblings := siblingSchemaSet(captureSchema)
	for _, want := range []string{fanoutSchema, fanoutSchema + walStateSchema} {
		if _, ok := siblings[want]; !ok {
			t.Fatalf("sibling set missing %q: %v", want, siblings)
		}
	}
	for _, own := range []string{captureSchema, captureSchema + walStateSchema} {
		if _, ok := siblings[own]; ok {
			t.Fatalf("own schema %q must not be a sibling", own)
		}
	}
	if got := siblingSchemaSet(captureSchema + walStateSchema); len(got) != len(siblings) {
		t.Fatalf("state expectation must yield the same sibling set: %v", got)
	}
}

// 首帧探测只看第一帧,且长度/CRC/JSON 任一不合法时不判定 schema。
func TestFirstFrameSchemaReadsOnlyLeadingFrame(t *testing.T) {
	record, err := encodeCaptureRecord(testEnvelope("probe", 1))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame("example.usage.capture/v0", record)
	if err != nil {
		t.Fatal(err)
	}
	tail, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	schema, ok := firstFrameSchema(append(frame, tail...))
	if !ok || schema != "example.usage.capture/v0" {
		t.Fatalf("firstFrameSchema = %q %v", schema, ok)
	}
	if _, ok := firstFrameSchema(frame[:len(frame)-1]); ok {
		t.Fatal("truncated frame must not yield a schema")
	}
	if _, ok := firstFrameSchema(nil); ok {
		t.Fatal("empty data must not yield a schema")
	}
}

// 所有 spool 的 schema 都必须登记,否则兄弟判定会把它当成未知 schema 隔离掉。
func TestKnownWALSchemasCoverEverySpool(t *testing.T) {
	registered := map[string]bool{}
	for _, schema := range knownWALSchemas() {
		registered[schema] = true
	}
	for _, schema := range []string{captureSchema, fanoutSchema} {
		if !registered[schema] {
			t.Fatalf("schema %q is not registered in knownWALSchemas", schema)
		}
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run 'TestSiblingSchemaSet|TestFirstFrameSchema|TestKnownWALSchemas' ./internal/usage/realtime/`
Expected: FAIL，编译错误 `undefined: siblingSchemaSet` / `firstFrameSchema` / `knownWALSchemas`

- [ ] **Step 3: 写实现**

```go
package realtime

import (
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"strings"
)

// knownWALSchemas 列出本进程会写的全部 WAL schema。兄弟判定依赖它:
// 未登记的 schema 会被当成未知版本整文件隔离,所以新增 spool 必须登记。
func knownWALSchemas() []string {
	return []string{captureSchema, fanoutSchema}
}

// siblingSchemaSet 返回「不是本 spool、但属于本进程其他 spool」的 schema 集合(含 state 变体)。
// 命中它说明根目录放错了,应当继续 fail-closed,而不是把对方的数据挪走。
func siblingSchemaSet(expected string) map[string]struct{} {
	base := strings.TrimSuffix(expected, walStateSchema)
	siblings := map[string]struct{}{}
	for _, schema := range knownWALSchemas() {
		if schema == base {
			continue
		}
		siblings[schema] = struct{}{}
		siblings[schema+walStateSchema] = struct{}{}
	}
	return siblings
}

// firstFrameSchema 只解析 offset 0 的首帧并返回它声明的 schema。
// 长度、CRC、JSON 任一不合法时返回 false:那属于坏尾恢复的范畴,不是 schema 问题。
func firstFrameSchema(data []byte) (string, bool) {
	if len(data) < 8 {
		return "", false
	}
	length := int(binary.BigEndian.Uint32(data[:4]))
	if length > maxFramePayload || 4+length+4 > len(data) {
		return "", false
	}
	payload := data[4 : 4+length]
	if crc32.ChecksumIEEE(payload) != binary.BigEndian.Uint32(data[4+length:4+length+4]) {
		return "", false
	}
	var envelope walEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return "", false
	}
	return envelope.Schema, envelope.Schema != ""
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run 'TestSiblingSchemaSet|TestFirstFrameSchema|TestKnownWALSchemas' ./internal/usage/realtime/`
Expected: PASS（3 条）

- [ ] **Step 5: 全包回归**

Run: `go test -count=1 ./internal/usage/realtime/`
Expected: ok（本任务未改生产路径）

---

### Task 2: 隔离区常量、fs 原语与注入点

**Files:**
- Modify: `internal/usage/realtime/wal.go`（常量块、`segmentWAL` 新字段）
- Modify: `internal/usage/realtime/wal_fs.go`（新增两个 fs 包装）
- Create: `internal/usage/realtime/wal_quarantine_fs_test.go`

**Interfaces:**
- Consumes: Task 1 无
- Produces: 常量 `quarantineDirName`、`QuarantineDiskLimit`、`quarantineMaxGroups`；`func (wal *segmentWAL) fsPublishNoReplace(source, target string) error`；`func (wal *segmentWAL) fsReadSubdir(name string) ([]os.DirEntry, error)`；`segmentWAL.moveHook func(source, target string) error`

- [ ] **Step 1: 写失败测试**

```go
package realtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fsPublishNoReplace 必须是「移动」:源消失、目标出现、内容一致,且目标已存在时报错不覆盖。
func TestFsPublishNoReplaceMovesWithoutOverwrite(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	source := filepath.Join(root, "move-me")
	if err := os.WriteFile(source, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := spool.wal.fsEnsureSubdir(quarantineDirName); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, quarantineDirName, "moved")
	if err := spool.wal.fsPublishNoReplace(source, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source must be gone: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "payload" {
		t.Fatalf("target = %q %v", data, err)
	}
	if err := os.WriteFile(source, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := spool.wal.fsPublishNoReplace(source, target); err == nil {
		t.Fatal("publishing over an existing target must fail")
	}
}

// moveHook 是移动失败的注入点:失败时源文件必须原样保留。
func TestMoveHookKeepsSourceOnFailure(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.wal.moveHook = func(string, string) error { return errors.New("move refused") }
	source := filepath.Join(root, "keep-me")
	if err := os.WriteFile(source, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := spool.wal.fsPublishNoReplace(source, filepath.Join(root, quarantineDirName, "moved")); err == nil {
		t.Fatal("moveHook error must surface")
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("source must survive a failed move: %v", err)
	}
}

// fsReadSubdir 读子目录;子目录不存在时返回空列表而不是错误。
func TestFsReadSubdirTreatsMissingAsEmpty(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	entries, err := spool.wal.fsReadSubdir(quarantineDirName)
	if err != nil || len(entries) != 0 {
		t.Fatalf("missing subdir = %v %v", entries, err)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run 'TestFsPublishNoReplace|TestMoveHook|TestFsReadSubdir' ./internal/usage/realtime/`
Expected: FAIL，编译错误 `undefined: quarantineDirName` / `fsPublishNoReplace` / `fsReadSubdir` / `moveHook`

- [ ] **Step 3: 写实现**

在 `internal/usage/realtime/wal.go` 的第一个 const 块内（`walStateSuffix` 之后）追加：

```go
	quarantineDirName = "quarantine"
	// QuarantineDiskLimit 是隔离区自己的上限:它不计入 spool 磁盘预算,
	// 否则隔离字节会挤掉采集准入额度且永远不可回收。
	QuarantineDiskLimit = 128 << 20
	quarantineMaxGroups = 16
```

在 `segmentWAL` 结构体的 hook 区（`truncateHook` 之后）追加一行：

```go
	moveHook                              func(string, string) error
```

在 `internal/usage/realtime/wal_fs.go` 追加：

```go
// fsPublishNoReplace 把 source 移到 target:目标已存在时失败,不覆盖。
// 用 rename 语义而不是「复制后截断」,隔离一个 128MiB 段也只是常数时间。
func (wal *segmentWAL) fsPublishNoReplace(source, target string) error {
	if wal.moveHook != nil {
		return wal.moveHook(source, target)
	}
	if !wal.secure {
		if err := os.Link(source, target); err != nil {
			return err
		}
		return os.Remove(source)
	}
	return appdata.PublishUsageAtomicNoReplace(wal.fsRelative(source), wal.fsRelative(target))
}

// fsReadSubdir 列出 root 下某个子目录;子目录不存在视为空,隔离区尚未建立时也能统计。
func (wal *segmentWAL) fsReadSubdir(name string) ([]os.DirEntry, error) {
	var entries []os.DirEntry
	var err error
	if !wal.secure {
		entries, err = os.ReadDir(filepath.Join(wal.root, name))
	} else {
		entries, err = appdata.SecureReadDir(filepath.Join(wal.relativeRoot, name))
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run 'TestFsPublishNoReplace|TestMoveHook|TestFsReadSubdir' ./internal/usage/realtime/`
Expected: PASS（3 条）

- [ ] **Step 5: 全包回归与格式**

Run: `go test -count=1 ./internal/usage/realtime/ && gofmt -l internal/usage/realtime`
Expected: ok；`gofmt -l` 无输出

---

### Task 3: 外来文件预扫与成组隔离

**Files:**
- Create: `internal/usage/realtime/wal_quarantine_schema.go`
- Create: `internal/usage/realtime/wal_quarantine_schema_test.go`
- Modify: `internal/usage/realtime/wal_segment.go:30-43`（`recover()` 前置调用）
- Modify: `internal/usage/realtime/wal_index.go:39-70`（`rebuildIndexLocked()` 前置调用）

**Interfaces:**
- Consumes: Task 1 的 `siblingSchemaSet` / `firstFrameSchema`；Task 2 的 `fsPublishNoReplace` / `quarantineDirName`
- Produces: `func (wal *segmentWAL) quarantineForeignSchemaLocked() error`；`type quarantineManifest struct{...}`；组名形如 `schema-<uuid>`

- [ ] **Step 1: 写失败测试**

```go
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
	if err == nil {
		t.Fatal("expected the first open to fail before the hook is installed")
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
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run 'TestOpenQuarantines|TestQuarantineIs|TestSiblingSchemaStill|TestQuarantineKeeps|TestQuarantineMoveFailure' ./internal/usage/realtime/`
Expected: FAIL，编译错误 `undefined: quarantineManifest` / `quarantineForeignSchemaLocked`

- [ ] **Step 3: 写实现**

新建 `internal/usage/realtime/wal_quarantine_schema.go`：

```go
package realtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// quarantineManifest 只记录元数据:隔离是 O(1) 的 rename,不解析外来记录,
// 所以这里没有帧数——统计帧数要读完整文件,会把打开变成 O(数据量)。
type quarantineManifest struct {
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
func (wal *segmentWAL) quarantineForeignSchemaLocked() error {
	foreign, err := wal.collectForeignFilesLocked()
	if err != nil || len(foreign) == 0 {
		return err
	}
	group := "schema-" + uuid.NewString()
	if err := wal.fsEnsureSubdir(quarantineDirName); err != nil {
		return err
	}
	manifest := quarantineManifest{Reason: "schema_mismatch", Schema: foreign[0].schema,
		QuarantinedAt: time.Now().UTC()}
	for _, file := range foreign {
		name := filepath.Base(file.path)
		wal.noteSegmentNumber(file.path)
		wal.noteStateNumber(file.path)
		target := filepath.Join(wal.root, quarantineDirName, group+"--"+name)
		if err := wal.fsPublishNoReplace(file.path, target); err != nil {
			return fmt.Errorf("quarantine %s: %w", name, err)
		}
		manifest.Files = append(manifest.Files, quarantineManifestFile{Name: name, Bytes: file.size})
	}
	if err := wal.writeQuarantineManifest(group, manifest); err != nil {
		return err
	}
	if err := wal.fsSyncSubdir(quarantineDirName); err != nil {
		return err
	}
	if err := wal.fsSyncRoot(); err != nil {
		return err
	}
	notifyQuarantine(QuarantineEvent{Spool: wal.eventSpoolName(), Group: group, Schema: manifest.Schema,
		Files: len(manifest.Files)})
	return wal.evictQuarantineLocked(group)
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

// readFirstFrameSchema 读首帧长度头后只多读这一帧,避免把整个段读进内存。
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
	head := make([]byte, min(info.Size(), int64(maxFramePayload)+walFrameOverhead))
	read, err := file.Read(head)
	if err != nil && read == 0 {
		return "", info.Size(), nil
	}
	schema, ok := firstFrameSchema(head[:read])
	if !ok {
		return "", info.Size(), nil
	}
	return schema, info.Size(), nil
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
```

在 `internal/usage/realtime/wal_segment.go` 的 `recover()` 开头插入（`paths, err := wal.segmentPaths()` 之前）：

```go
	if err := wal.quarantineForeignSchemaLocked(); err != nil {
		return err
	}
```

在 `internal/usage/realtime/wal_index.go` 的 `rebuildIndexLocked()` 里，`cleanupCompactionTempsLocked()` 之后、`cleanupSupersededStateLocked()` 之前插入同样 3 行。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run 'TestOpenQuarantines|TestQuarantineIs|TestSiblingSchemaStill|TestQuarantineKeeps|TestQuarantineMoveFailure' ./internal/usage/realtime/`
Expected: PASS（5 条）。`evictQuarantineLocked` 与 `notifyQuarantine` 由 Task 4、Task 5 提供；本任务先写空实现占位：在同文件加 `func (wal *segmentWAL) evictQuarantineLocked(string) error { return nil }` 与 `func notifyQuarantine(QuarantineEvent) {}`、`type QuarantineEvent struct{ Spool, Group, Schema string; Files int }`，Task 4/5 再替换为真实实现。

- [ ] **Step 5: 全包回归**

Run: `go test -count=1 ./internal/usage/realtime/`
Expected: ok。若 `TestCaptureAndFanoutUseDifferentSchemasAndRoots` 失败，说明兄弟判定漏了——修判定，不要改那条契约测试。

---

### Task 4: 隔离区有界与淘汰

**Files:**
- Create: `internal/usage/realtime/wal_quarantine_budget.go`
- Create: `internal/usage/realtime/wal_quarantine_budget_test.go`
- Modify: `internal/usage/realtime/wal_recovery.go:19-35`（`computeDiskUsage` 跳过隔离区）
- Modify: `internal/usage/realtime/wal_segment.go:152-161`（坏尾隔离预算改对照隔离上限）
- Modify: `internal/usage/realtime/wal_quarantine_schema.go`（替换 Task 3 的 `evictQuarantineLocked` 占位）

**Interfaces:**
- Consumes: Task 2 的 `fsReadSubdir` / `QuarantineDiskLimit` / `quarantineMaxGroups`
- Produces: `func (wal *segmentWAL) quarantineUsage() (int64, []quarantineGroup, error)`；`func (wal *segmentWAL) evictQuarantineLocked(keep string) error`；`type quarantineGroup struct{ name string; bytes int64; modified time.Time; files []string }`

- [ ] **Step 1: 写失败测试**

```go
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
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run 'TestQuarantineBytesAreExcluded|TestEvictQuarantine' ./internal/usage/realtime/`
Expected: FAIL（`undefined: quarantineLimit` 等，以及 `computeDiskUsage` 仍统计隔离区）

- [ ] **Step 3: 写实现**

`segmentWAL` 结构体追加两个可注入上限（放在 `limit, maxSegmentSize, diskBudget` 那一行下面）：

```go
	quarantineLimit, quarantineGroupLimit  int64
```

`openSegmentWAL` 与 `openSecureSegmentWAL` 构造 `&segmentWAL{...}` 时补默认值：

```go
		quarantineLimit: QuarantineDiskLimit, quarantineGroupLimit: quarantineMaxGroups,
```

`internal/usage/realtime/wal_recovery.go` 的 `computeDiskUsage` 回调改为跳过隔离子树：

```go
	err := filepath.WalkDir(wal.root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == quarantineDirName && path != wal.root {
				return filepath.SkipDir
			}
			return nil
		}
		info, statErr := entry.Info()
		if statErr != nil {
			return statErr
		}
		total += info.Size()
		return nil
	})
```

`internal/usage/realtime/wal_segment.go` 的 `quarantineTail` 前 4 行改为对照隔离区上限：

```go
	used, _, err := wal.quarantineUsage()
	if err != nil {
		return err
	}
	if int64(len(tail.tail)) > wal.quarantineLimit-used {
		return &SpoolCapacityError{Spool: wal.spoolKind, Used: used,
			Required: int64(len(tail.tail)), Limit: wal.quarantineLimit}
	}
```

新建 `internal/usage/realtime/wal_quarantine_budget.go`：

```go
package realtime

import (
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// quarantineGroup 是隔离区的淘汰单位:一次 schema 隔离产生的整组文件,
// 或一个历史坏尾 .corrupt 文件(它自己就是一组)。
type quarantineGroup struct {
	name     string
	bytes    int64
	modified time.Time
	files    []string
}

func (wal *segmentWAL) quarantineUsage() (int64, []quarantineGroup, error) {
	entries, err := wal.fsReadSubdir(quarantineDirName)
	if err != nil {
		return 0, nil, err
	}
	byName := map[string]*quarantineGroup{}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return 0, nil, infoErr
		}
		name := quarantineGroupName(entry.Name())
		group := byName[name]
		if group == nil {
			group = &quarantineGroup{name: name}
			byName[name] = group
		}
		group.bytes += info.Size()
		group.files = append(group.files, entry.Name())
		if info.ModTime().After(group.modified) {
			group.modified = info.ModTime()
		}
		total += info.Size()
	}
	groups := make([]quarantineGroup, 0, len(byName))
	for _, group := range byName {
		groups = append(groups, *group)
	}
	sort.Slice(groups, func(a, b int) bool { return groups[a].modified.Before(groups[b].modified) })
	return total, groups, nil
}

// quarantineGroupName 把一组文件折回组名:schema 隔离用 "schema-<uuid>" 前缀,
// 历史坏尾文件没有组名,各自成组。
func quarantineGroupName(fileName string) string {
	if index := strings.Index(fileName, "--"); index > 0 {
		return fileName[:index]
	}
	if index := strings.Index(fileName, ".manifest"); index > 0 {
		return fileName[:index]
	}
	return fileName
}

// evictQuarantineLocked 把隔离区压回上限内,按最旧优先整组删除;keep 是本次刚产生的组,
// 永不删除——刚挪走就删等于没有「只挪不删」。
func (wal *segmentWAL) evictQuarantineLocked(keep string) error {
	total, groups, err := wal.quarantineUsage()
	if err != nil {
		return err
	}
	count := int64(len(groups))
	for _, group := range groups {
		if total <= wal.quarantineLimit && count <= wal.quarantineGroupLimit {
			return nil
		}
		if group.name == keep {
			continue
		}
		for _, file := range group.files {
			if err := wal.fsRemove(filepath.Join(wal.root, quarantineDirName, file)); err != nil {
				return err
			}
		}
		notifyQuarantine(QuarantineEvent{Spool: wal.eventSpoolName(), Group: group.name,
			Evicted: true, Files: len(group.files), Bytes: group.bytes})
		total -= group.bytes
		count--
	}
	return nil
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run 'TestQuarantineBytesAreExcluded|TestEvictQuarantine' ./internal/usage/realtime/`
Expected: PASS（3 条）

- [ ] **Step 5: 全包回归**

Run: `go test -count=1 ./internal/usage/realtime/`
Expected: ok（`wal_quarantine_test.go` 的既有坏尾测试必须继续通过）

---

### Task 5: 隔离事件观察者与包级统计

**Files:**
- Create: `internal/usage/realtime/quarantine_stats.go`
- Create: `internal/usage/realtime/quarantine_stats_test.go`
- Modify: `internal/usage/realtime/wal_quarantine_schema.go`（删掉 Task 3 的 `notifyQuarantine` 占位）

**Interfaces:**
- Consumes: Task 4 的 `quarantineUsage`
- Produces: `type QuarantineStats struct{ Groups, Bytes int64; LastAt time.Time }`；`func CaptureQuarantineStats() (QuarantineStats, error)`；`type QuarantineEvent struct{...}`；`func SetQuarantineObserver(observer func(QuarantineEvent))`

- [ ] **Step 1: 写失败测试**

```go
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
	if len(events) == 0 || events[0].Schema != "example.usage.capture/v0" || events[0].Evicted {
		t.Fatalf("events = %+v", events)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run 'TestQuarantineStats|TestQuarantineObserver' ./internal/usage/realtime/`
Expected: FAIL，`undefined: QuarantineStats` / `SetQuarantineObserver`

- [ ] **Step 3: 写实现**

新建 `internal/usage/realtime/quarantine_stats.go`：

```go
package realtime

import (
	"sync"
	"time"

	"cursor/internal/appdata"
)

// QuarantineStats 描述隔离区现状。按磁盘计算,不依赖某个实例的内存记录:
// 第一个打开 spool 的实例才会真正隔离,其余实例也要能看到结果。
type QuarantineStats struct {
	Groups int64     `json:"groups"`
	Bytes  int64     `json:"bytes"`
	LastAt time.Time `json:"lastAt"`
}

// QuarantineEvent 是隔离与淘汰的通知。realtime 不导入 logger,
// 由 internal/app 注册观察者写日志。
type QuarantineEvent struct {
	Spool   string
	Group   string
	Schema  string
	Files   int
	Bytes   int64
	Evicted bool
}

var (
	quarantineObserverMu sync.RWMutex
	quarantineObserver   func(QuarantineEvent)
)

func SetQuarantineObserver(observer func(QuarantineEvent)) {
	quarantineObserverMu.Lock()
	quarantineObserver = observer
	quarantineObserverMu.Unlock()
}

func notifyQuarantine(event QuarantineEvent) {
	quarantineObserverMu.RLock()
	observer := quarantineObserver
	quarantineObserverMu.RUnlock()
	if observer != nil {
		observer(event)
	}
}

// QuarantineStats 供已打开 spool 的调用方读取隔离区现状。
func (spool *CaptureSpool) QuarantineStats() (QuarantineStats, error) {
	return spool.wal.quarantineStats()
}

// CaptureQuarantineStats 在不打开 spool 的情况下读取隔离区现状,
// spool 打不开时(正是隔离最可能发生的时候)也要能报出数字。
func CaptureQuarantineStats() (QuarantineStats, error) {
	probe := &segmentWAL{root: appdata.UsageCaptureSpoolRootPath(), secure: true,
		relativeRoot: captureSpoolRelativeRoot()}
	return probe.quarantineStats()
}

func (wal *segmentWAL) quarantineStats() (QuarantineStats, error) {
	total, groups, err := wal.quarantineUsage()
	if err != nil {
		return QuarantineStats{}, err
	}
	stats := QuarantineStats{Groups: int64(len(groups)), Bytes: total}
	for _, group := range groups {
		if group.modified.After(stats.LastAt) {
			stats.LastAt = group.modified
		}
	}
	return stats, nil
}
```

在 `internal/usage/realtime/capture_spool.go` 追加（`OpenCaptureSpool` 之后）：

```go
// captureSpoolRelativeRoot 返回 capture spool 相对 usage 数据根的路径,
// secure fs 的全部入口都只接受相对路径。
func captureSpoolRelativeRoot() string {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), appdata.UsageCaptureSpoolRootPath())
	if err != nil {
		return "capture-spool"
	}
	return relative
}
```

删除 Task 3 里 `notifyQuarantine` 与 `QuarantineEvent` 的占位定义。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run 'TestQuarantineStats|TestQuarantineObserver' ./internal/usage/realtime/`
Expected: PASS（2 条）

- [ ] **Step 5: 全包回归与跨编译**

Run: `go test -count=1 ./internal/usage/realtime/ && GOOS=windows go build ./internal/usage/realtime/ && GOOS=linux go build ./internal/usage/realtime/`
Expected: 全部 ok

---

### Task 6: 混合文件的尾部隔离与悬空 put 清理

**Files:**
- Modify: `internal/usage/realtime/wal_segment.go:66`（去掉 `ErrSchemaMismatch` 豁免）
- Modify: `internal/usage/realtime/wal_index.go:158`（同上）
- Modify: `internal/usage/realtime/wal_index.go:39-70`（隔离过段之后强制轮转 state）
- Create: `internal/usage/realtime/wal_quarantine_mixed_test.go`

**Interfaces:**
- Consumes: Task 3 的预扫（保证首帧是本 schema，尾部才可能混入外来帧）
- Produces: 无新导出

- [ ] **Step 1: 写失败测试**

```go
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
	segment := spool.wal.activePath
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
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run TestMixedSegment ./internal/usage/realtime/`
Expected: FAIL，打开返回 `realtime WAL schema mismatch`

- [ ] **Step 3: 写实现**

`wal_segment.go:66` 的条件去掉 mismatch 豁免（保留 `ErrSegmentTooLarge`）：

```go
	if err == nil || errors.Is(err, ErrSegmentTooLarge) || !quarantine {
		return records, err
	}
```

`wal_index.go:155` 的条件同样去掉豁免：

```go
	if decodeErr != nil {
		corrupt := corruptStateData{path: path, data: data, records: records, offset: offset, cause: decodeErr}
		return wal.recoverCorruptStateLocked(corrupt)
	}
```

（原第 159-161 行的 `if decodeErr != nil { return nil, nil, decodeErr }` 分支随之删除。）

`rebuildIndexLocked` 在 `recomputeStaleBytesLocked()` 之前追加：隔离过段但 state 仍在时，悬空 put 必须靠一次 canonical 轮转清掉。

```go
	if wal.quarantinedThisRun {
		if _, err := wal.rotateStateLocked(); err != nil {
			return err
		}
	}
```

`quarantineForeignSchemaLocked` 成功移动后置位 `wal.quarantinedThisRun = true`。先在 `internal/usage/realtime/wal.go` 的 `segmentWAL` 里声明该字段，与 `closed` 合并成一行：

```go
	closed, quarantinedThisRun                   bool
```

注意 `rotateStateLocked` 返回 `(bool, error)`，容量不足时返回 `(false, nil)`；这里只关心错误，悬空 put 在下一次压缩时仍会被清掉。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run TestMixedSegment ./internal/usage/realtime/`
Expected: PASS

- [ ] **Step 5: 全包回归**

Run: `go test -count=1 ./internal/usage/realtime/`
Expected: ok（尤其 `wal_state_recovery_test.go`、`wal_restart_quarantine_test.go`、`wal_crash_index_test.go`）

---

### Task 7: secure 生产路径覆盖

**Files:**
- Create: `internal/usage/realtime/wal_quarantine_secure_test.go`

**Interfaces:**
- Consumes: Task 3–5 的全部实现
- Produces: 无

- [ ] **Step 1: 写失败测试**

```go
package realtime

import (
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
)

// secure 路径(生产)走 appdata 的 no-follow 原子操作,必须与非 secure 行为一致。
func TestSecureOpenQuarantinesForeignSchemaGroup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	root := appdata.UsageCaptureSpoolRootPath()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeForeignSegment(t, root, "00000000000000000239.wal", "example.usage.capture/v0")
	writeForeignState(t, root, "00000000000000017456.state", "example.usage.capture/v0")
	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatalf("secure open must succeed: %v", err)
	}
	defer spool.Close()
	if err := spool.SubmitDurable(t.Context(), testEnvelope("secure", 1)); err != nil {
		t.Fatal(err)
	}
	stats, err := CaptureQuarantineStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Groups != 1 || stats.Bytes == 0 {
		t.Fatalf("stats = %+v", stats)
	}
	if _, err := os.Stat(filepath.Join(root, "00000000000000000239.wal")); !os.IsNotExist(err) {
		t.Fatalf("foreign segment must leave the root: %v", err)
	}
}
```

- [ ] **Step 2: 跑测试确认失败或通过**

Run: `go test -count=1 -run TestSecureOpenQuarantines ./internal/usage/realtime/`
Expected: 若 secure 分支有路径转换错误（`fsRelative` 用错），这里会 FAIL；修到 PASS。常见错因：`fsCreateTemp` 在 secure 下返回相对路径，`fsFinalize` 的第一个参数**不能**再过 `fsRelative`。

- [ ] **Step 3: 修实现（若失败）**

按错误信息修 `wal_quarantine_schema.go` 的路径转换；不要在测试里绕过 secure 分支。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run TestSecureOpenQuarantines ./internal/usage/realtime/`
Expected: PASS

- [ ] **Step 5: 全包回归**

Run: `go test -count=1 ./internal/usage/realtime/`
Expected: ok

---

### Task 8: 健康字段（`AgentHealth` + `RuntimeHealth`）

**Files:**
- Modify: `internal/usage/types.go:235-256`
- Modify: `internal/usage/runtime/realtime_hook.go:34-50, 58-76`
- Modify: `internal/usage/runtime/otel_hook.go:234-253`（新增 setter）
- Create: `internal/usage/runtime/realtime_quarantine_health_test.go`

**Interfaces:**
- Consumes: Task 5 的 `realtime.QuarantineStats`
- Produces: `AgentHealth.CaptureQuarantinedGroups/CaptureQuarantinedBytes/CaptureSpoolUnavailableSince int64`；`(*RuntimeHealth).setCaptureQuarantine(groups, bytes int64)`；`(*RuntimeHealth).setCaptureSpoolUnavailable(at time.Time)`；`(*RuntimeHealth).clearCaptureSpoolUnavailable()`

- [ ] **Step 1: 写失败测试**

```go
package runtime

import (
	"testing"
	"time"

	"cursor/internal/usage"
)

// 三个数值字段必须能穿过 Project 到达 AgentHealth。
func TestRuntimeHealthProjectsQuarantineFields(t *testing.T) {
	health := NewRuntimeHealth()
	health.setCaptureQuarantine(2, 4096)
	moment := time.Now().UTC().Truncate(time.Millisecond)
	health.setCaptureSpoolUnavailable(moment)
	projected := health.Project(usage.AgentHealth{})
	if projected.CaptureQuarantinedGroups != 2 || projected.CaptureQuarantinedBytes != 4096 {
		t.Fatalf("projected = %+v", projected)
	}
	if projected.CaptureSpoolUnavailableSince != moment.UnixMilli() {
		t.Fatalf("unavailable since = %d, want %d", projected.CaptureSpoolUnavailableSince, moment.UnixMilli())
	}
	health.clearCaptureSpoolUnavailable()
	if health.Project(usage.AgentHealth{}).CaptureSpoolUnavailableSince != 0 {
		t.Fatal("clear must reset the unavailable timestamp")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run TestRuntimeHealthProjectsQuarantine ./internal/usage/runtime/`
Expected: FAIL，`undefined: setCaptureQuarantine`

- [ ] **Step 3: 写实现**

`internal/usage/types.go` 的 `AgentHealth` 在 `FanoutDuplicateRisk` 之后追加：

```go
	CaptureQuarantinedGroups     int64     `json:"captureQuarantinedGroups"`
	CaptureQuarantinedBytes      int64     `json:"captureQuarantinedBytes"`
	CaptureSpoolUnavailableSince int64     `json:"captureSpoolUnavailableSince"`
```

`RuntimeHealth` 结构体追加三个字段：

```go
	captureQuarantinedGroups int64
	captureQuarantinedBytes  int64
	captureUnavailableSince  int64
```

`Project` 在 `base.OverlayCursor, base.RawCursor = ...` 之后追加：

```go
	base.CaptureQuarantinedGroups, base.CaptureQuarantinedBytes = health.captureQuarantinedGroups, health.captureQuarantinedBytes
	base.CaptureSpoolUnavailableSince = health.captureUnavailableSince
```

`internal/usage/runtime/otel_hook.go` 的 setter 区追加：

```go
func (health *RuntimeHealth) setCaptureQuarantine(groups, bytes int64) {
	health.update(func(state *RuntimeHealth) {
		state.captureQuarantinedGroups, state.captureQuarantinedBytes = groups, bytes
	})
}

func (health *RuntimeHealth) setCaptureSpoolUnavailable(at time.Time) {
	health.update(func(state *RuntimeHealth) { state.captureUnavailableSince = at.UnixMilli() })
}

func (health *RuntimeHealth) clearCaptureSpoolUnavailable() {
	health.update(func(state *RuntimeHealth) { state.captureUnavailableSince = 0 })
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run TestRuntimeHealthProjectsQuarantine ./internal/usage/runtime/`
Expected: PASS

- [ ] **Step 5: 回归**

Run: `go test -count=1 ./internal/usage/... ./internal/bridge/`
Expected: ok（`AgentHealth` 被 IPC 严格解码共用同一结构体，双端自动一致）

---

### Task 9: `RealtimeHook` 降级启动与隔离统计刷新

**Files:**
- Modify: `internal/usage/runtime/realtime_hook.go:96-146, 198-215`
- Create: `internal/usage/runtime/realtime_hook_degraded_test.go`

**Interfaces:**
- Consumes: Task 5 的 `realtime.CaptureQuarantineStats`；Task 8 的三个 setter
- Produces: `RealtimeHookConfig.OpenRetryInitial/OpenRetryMax time.Duration`、`RealtimeHookConfig.QuarantineStats func() (realtime.QuarantineStats, error)`

- [ ] **Step 1: 写失败测试**

```go
package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

// 打不开 capture spool 时 Start 必须降级返回 nil,并在后台重试到成功。
func TestRealtimeHookDegradesWhenSpoolCannotOpenAndRecovers(t *testing.T) {
	var attempts atomic.Int64
	spool := &captureSpoolStub{}
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Health: health,
		RetryInterval: time.Millisecond, OpenRetryInitial: time.Millisecond, OpenRetryMax: 5 * time.Millisecond,
		OpenSpool: func() (CaptureReplaySpool, error) {
			if attempts.Add(1) < 3 {
				return nil, errors.New("schema mismatch")
			}
			return spool, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := hook.Start(ctx); err != nil {
		t.Fatalf("degraded start must not fail: %v", err)
	}
	if projected := health.Project(usage.AgentHealth{}); projected.LastError != "capture_spool_open_failed" ||
		projected.CaptureSpoolUnavailableSince == 0 {
		t.Fatalf("degraded health = %+v", projected)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if projected := health.Project(usage.AgentHealth{}); projected.CaptureSpoolUnavailableSince == 0 &&
			projected.LastError == "" {
			shutdownHook(t, hook)
			return
		}
		time.Sleep(time.Millisecond)
	}
	shutdownHook(t, hook)
	t.Fatalf("hook never recovered: %+v", health.Project(usage.AgentHealth{}))
}

// 退避等待期间 Shutdown 必须立即返回。
func TestRealtimeHookShutdownInterruptsOpenRetryBackoff(t *testing.T) {
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Health: health,
		RetryInterval: time.Millisecond, OpenRetryInitial: time.Minute, OpenRetryMax: time.Minute,
		OpenSpool: func() (CaptureReplaySpool, error) { return nil, errors.New("schema mismatch") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	shutdownHook(t, hook)
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("shutdown waited %s for the backoff", elapsed)
	}
}

// 隔离统计每轮刷新进健康状态。
func TestRealtimeHookPublishesQuarantineStats(t *testing.T) {
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Health: health,
		RetryInterval: time.Millisecond, OpenSpool: func() (CaptureReplaySpool, error) { return &captureSpoolStub{}, nil },
		QuarantineStats: func() (realtime.QuarantineStats, error) {
			return realtime.QuarantineStats{Groups: 3, Bytes: 9000}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if projected := health.Project(usage.AgentHealth{}); projected.CaptureQuarantinedGroups == 3 &&
			projected.CaptureQuarantinedBytes == 9000 {
			shutdownHook(t, hook)
			return
		}
		time.Sleep(time.Millisecond)
	}
	shutdownHook(t, hook)
	t.Fatal("quarantine stats never reached health")
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run 'TestRealtimeHookDegrades|TestRealtimeHookShutdownInterrupts|TestRealtimeHookPublishes' ./internal/usage/runtime/`
Expected: FAIL，`unknown field OpenRetryInitial`

- [ ] **Step 3: 写实现**

`RealtimeHookConfig` 追加三个字段：

```go
	// OpenRetryInitial/OpenRetryMax 控制 capture spool 打不开后的退避重试。
	// 与 RetryInterval 分开:那个旋钮服务 drain 循环,不能一值两用。
	OpenRetryInitial time.Duration
	OpenRetryMax     time.Duration
	QuarantineStats  func() (realtime.QuarantineStats, error)
```

`NewRealtimeHook` 追加默认值（常量放在 `defaultRuntimeRetryInterval` 旁）：

```go
const (
	defaultCaptureOpenRetryInitial = 5 * time.Second
	defaultCaptureOpenRetryMax     = 5 * time.Minute
)

	if config.OpenRetryInitial <= 0 {
		config.OpenRetryInitial = defaultCaptureOpenRetryInitial
	}
	if config.OpenRetryMax < config.OpenRetryInitial {
		config.OpenRetryMax = defaultCaptureOpenRetryMax
	}
	if config.QuarantineStats == nil {
		config.QuarantineStats = realtime.CaptureQuarantineStats
	}
```

`Start` 改成降级：打开动作挪进 worker 闭包。

```go
func (hook *RealtimeHook) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("realtime hook context is required")
	}
	return hook.worker.start(ctx, hook.serve)
}

// serve 先把 capture spool 打开,打不开就记健康状态并退避重试:
// 捕获不可用不该让整个用量运行时起不来(dashboard 与明细查询与它无关)。
func (hook *RealtimeHook) serve(ctx context.Context) error {
	backoff := hook.config.OpenRetryInitial
	for {
		spool, err := hook.config.OpenSpool()
		if err == nil {
			hook.config.Health.clearCaptureSpoolUnavailable()
			hook.config.Health.clearFailure("capture_spool_open_failed")
			return hook.run(ctx, spool)
		}
		hook.config.Health.setFailure("capture_spool_open_failed")
		hook.config.Health.setCaptureSpoolUnavailable(time.Now().UTC())
		hook.publishQuarantineStats()
		if !waitInterval(ctx, backoff) {
			return nil
		}
		if backoff = backoff * 2; backoff > hook.config.OpenRetryMax {
			backoff = hook.config.OpenRetryMax
		}
	}
}

func (hook *RealtimeHook) publishQuarantineStats() {
	stats, err := hook.config.QuarantineStats()
	if err != nil {
		return
	}
	hook.config.Health.setCaptureQuarantine(stats.Groups, stats.Bytes)
}
```

`recordDrainHealth` 末尾追加一行 `hook.publishQuarantineStats()`（在 `clearFailure` 之后）。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 -run 'TestRealtimeHookDegrades|TestRealtimeHookShutdownInterrupts|TestRealtimeHookPublishes' ./internal/usage/runtime/`
Expected: PASS（3 条）

- [ ] **Step 5: 全包回归**

Run: `go test -count=1 ./internal/usage/runtime/ ./internal/usage/agent/`
Expected: ok（`startComponents` 不再因 capture spool 打不开而中止）

---

### Task 10: 桌面装配、失败码与带 cause 的日志

**Files:**
- Modify: `internal/usage/runtime/relay_realtime_hook.go:91-113`（新增失败码）
- Modify: `internal/app/usage_desktop.go:61-126`（health 提前创建）
- Modify: `internal/app/usage_desktop_resources.go:55-83`（投影新字段）
- Modify: `internal/app/runner_usage.go:12-36`、`internal/app/runner.go:190-200`（cause 日志）
- Modify: `internal/app/usage_agent.go:288-292`（OTel 降级带 cause）
- Modify: `internal/usage/runtime/otel_controller.go:53, 125`（回调带 cause）
- Create: `internal/app/usage_desktop_quarantine_test.go`

**Interfaces:**
- Consumes: Task 8 的健康字段、Task 5 的 `SetQuarantineObserver`
- Produces: `runtime.RelayCaptureStartFailureCode = "relay_capture_start_failed"`

- [ ] **Step 1: 写失败测试**

```go
package app

import (
	"context"
	"errors"
	"testing"

	usageRuntime "cursor/internal/usage/runtime"
	"cursor/internal/usage"
)

// 准备阶段失败时 RuntimeHealth 必须已经挂在 desktop 上,失败码不能丢。
func TestDesktopKeepsRuntimeHealthWhenRelayPreparationFails(t *testing.T) {
	desktop, err := newDesktopUsage(DesktopUsageConfig{}, desktopUsageDependencies{
		prepareRelay: func(usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
			return usageRuntime.RelayRealtimeComponents{}, errors.New("schema mismatch")
		},
	})
	if err == nil {
		t.Fatal("preparation failure must surface")
	}
	if desktop == nil || desktop.runtimeHealth == nil {
		t.Fatalf("desktop must keep its runtime health: %+v", desktop)
	}
	desktop.runtimeHealth.RecordRelayCaptureStartFailure()
	health := projectDesktopRuntimeHealth(usage.AgentHealth{}, desktop.runtimeHealth)
	if health.LastError != usageRuntime.RelayCaptureStartFailureCode {
		t.Fatalf("last error = %q", health.LastError)
	}
}

// 隔离统计即使没有失败码也要投影出去(现有实现在 LastError 为空时直接返回)。
func TestProjectDesktopRuntimeHealthAlwaysCopiesQuarantineFields(t *testing.T) {
	health := usageRuntime.NewRuntimeHealth()
	health.RecordCaptureQuarantine(2, 8192)
	projected := projectDesktopRuntimeHealth(usage.AgentHealth{}, health)
	if projected.CaptureQuarantinedGroups != 2 || projected.CaptureQuarantinedBytes != 8192 {
		t.Fatalf("projected = %+v", projected)
	}
}

// 捕获启动失败要单独记一行带 cause 的日志,原文案常量不变。
func TestStartDesktopModelProxyLogsCaptureCause(t *testing.T) {
	var message string
	var cause error
	err := startDesktopModelProxy(context.Background(), desktopProxyStartConfig{
		startCapture:      func(context.Context) error { return errors.New("schema mismatch") },
		startProxy:        func() error { return nil },
		logCaptureFailure: func(text string) { message = text },
		logCaptureCause:   func(err error) { cause = err },
	})
	if err != nil {
		t.Fatal(err)
	}
	if message != desktopUsageCaptureFailureMessage || cause == nil {
		t.Fatalf("message = %q cause = %v", message, cause)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test -count=1 -run 'TestDesktopKeepsRuntimeHealth|TestProjectDesktopRuntimeHealthAlways|TestStartDesktopModelProxyLogsCaptureCause' ./internal/app/`
Expected: FAIL，`undefined: RelayCaptureStartFailureCode` / `logCaptureCause`

- [ ] **Step 3: 写实现**

`internal/usage/runtime/relay_realtime_hook.go` 顶部追加常量与记录方法，`Start` 打开失败时记录：

```go
// RelayCaptureStartFailureCode 报告 relay 捕获 worker 未能启动,桌面侧失败码可原样到达 UI。
const RelayCaptureStartFailureCode = "relay_capture_start_failed"
```

```go
	spool, err := hook.config.OpenSpool()
	if err != nil {
		hook.config.Health.RecordRelayCaptureStartFailure()
		return safeHookError("open relay capture spool", err)
	}
```

`internal/usage/runtime/otel_hook.go` 追加两个导出记录方法（桌面侧 `internal/app` 要用）：

```go
// RecordRelayCaptureStartFailure 记录 relay 捕获启动失败,供桌面侧投影到 UI。
func (health *RuntimeHealth) RecordRelayCaptureStartFailure() {
	if health != nil {
		health.setFailure(RelayCaptureStartFailureCode)
	}
}

// RecordCaptureQuarantine 记录隔离区现状(组数与字节数)。
func (health *RuntimeHealth) RecordCaptureQuarantine(groups, bytes int64) {
	if health != nil {
		health.setCaptureQuarantine(groups, bytes)
	}
}
```

`internal/app/usage_desktop.go`：`prepareDesktopRelay` 增加 health 参数，`newDesktopUsage` 先建 health 再赋值。

```go
	health := usageRuntime.NewRuntimeHealth()
	desktop.runtimeHealth = health
	components, err := prepareDesktopRelay(config, deps, health)
	if err != nil {
		return desktop, err
	}
```

```go
func prepareDesktopRelay(config DesktopUsageConfig, deps desktopUsageDependencies,
	health *usageRuntime.RuntimeHealth) (usageRuntime.RelayRealtimeComponents, error) {
```

（函数体里删掉原来的 `health := usageRuntime.NewRuntimeHealth()` 一行；`desktop.runtimeHealth = components.RuntimeHealth` 那行保留也无害，值相同。）

`internal/app/usage_desktop_resources.go` 的 `projectDesktopRuntimeHealth` 改为先无条件拷贝数值字段：

```go
func projectDesktopRuntimeHealth(base usage.AgentHealth, health *usageRuntime.RuntimeHealth) usage.AgentHealth {
	local := health.Project(usage.AgentHealth{})
	base.CaptureQuarantinedGroups, base.CaptureQuarantinedBytes = local.CaptureQuarantinedGroups, local.CaptureQuarantinedBytes
	base.CaptureSpoolUnavailableSince = local.CaptureSpoolUnavailableSince
	if local.LastError == "" {
		return base
	}
	base.LastError, base.Recoverable, base.Action = local.LastError, local.Recoverable, local.Action
	return base
}
```

`internal/app/runner_usage.go` 的 `desktopProxyStartConfig` 增加 `logCaptureCause func(error)`，并在失败分支调用：

```go
		if err := config.startCapture(ctx); err != nil {
			if config.logCaptureFailure != nil {
				config.logCaptureFailure(desktopUsageCaptureFailureMessage)
			}
			if config.logCaptureCause != nil {
				config.logCaptureCause(err)
			}
		}
```

`internal/app/runner.go:196` 附近补上实参：

```go
		logCaptureCause: func(cause error) {
			logger.Errorf("%s: %v", desktopUsageCaptureFailureMessage, cause)
		},
```

`internal/usage/runtime/otel_controller.go`：回调签名带 cause。

```go
	OnStartupFailure  func(string, error)
```

```go
	if callback := controller.config.OnStartupFailure; callback != nil {
		controller.queueNotification(func() { callback(OTelStartupFailureCode, err) })
	}
```

`internal/app/usage_agent.go:290` 改成带日志的闭包：

```go
		OnStartupFailure: func(code string, cause error) {
			logger.Errorf("%s: %v", desktopUsageOTelDegradedMessage, cause)
			input.adapters.health.RecordOTelStartupFailure(code)
		},
```

`internal/app/runner_usage.go` 的常量块追加：

```go
	desktopUsageOTelDegradedMessage     = "OTel 采集降级启动，用量捕获继续运行"
```

并把该常量加进 `TestDesktopUsageFailureMessagesDoNotExposeTokens` 的检查列表。

最后，在 `NewDesktopUsage`（`internal/app/usage_desktop.go` 的导出构造器）里注册隔离事件日志：

```go
	realtime.SetQuarantineObserver(func(event realtime.QuarantineEvent) {
		if event.Evicted {
			logger.Infof("用量捕获隔离区淘汰: spool=%s group=%s files=%d bytes=%d",
				event.Spool, event.Group, event.Files, event.Bytes)
			return
		}
		logger.Infof("用量捕获隔离外来 schema: spool=%s group=%s schema=%s files=%d",
			event.Spool, event.Group, event.Schema, event.Files)
	})
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test -count=1 ./internal/app/ ./internal/usage/runtime/`
Expected: PASS；既有 fail-open 测试（`runner_failopen_test.go`、`usage_desktop_health_test.go`、`usage_desktop_failopen_test.go`）保持通过。

- [ ] **Step 5: 全仓回归**

Run: `go build ./... && go test -count=1 ./...`
Expected: ok

---

### Task 11: 真机副本探针、基线验证与 spec 回写

**Files:**
- Create: `internal/usage/realtime/quarantine_probe_test.go`
- Modify: `docs/spec/common-mistakes.md`（追加一条）

**Interfaces:**
- Consumes: Task 3–9 的全部实现
- Produces: env-gated 探针 `TestProbeQuarantineRealCaptureSpoolCopy`

- [ ] **Step 1: 写探针（默认跳过）**

```go
package realtime

import (
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/testhome"
)

// 真机副本探针:把真实 capture-spool 复制进临时 HOME 后打开,验证隔离在真实数据上成立。
// 只读真实目录,所有写入都发生在副本上。
func TestProbeQuarantineRealCaptureSpoolCopy(t *testing.T) {
	realHome := testhome.RealHome(t, "VIBEONE_PROBE_WAL_QUARANTINE",
		"设 VIBEONE_PROBE_WAL_QUARANTINE=1 单独运行:它会复制真实 capture-spool")
	source := filepath.Join(realHome, ".vibeone", "data", "usage", "capture-spool")
	before, err := os.ReadDir(source)
	if err != nil {
		t.Skipf("没有真实 capture-spool 可供复制: %v", err)
	}
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	target := appdata.UsageCaptureSpoolRootPath()
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, entry := range before {
		if entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(source, entry.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if err := os.WriteFile(filepath.Join(target, entry.Name()), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatalf("真实副本必须能打开: %v", err)
	}
	defer spool.Close()
	stats, err := CaptureQuarantineStats()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("隔离组=%d 字节=%d 最近=%s", stats.Groups, stats.Bytes, stats.LastAt)
	if err := spool.SubmitDurable(t.Context(), testEnvelope("probe", 1)); err != nil {
		t.Fatalf("隔离后必须能继续写入: %v", err)
	}
	after, err := os.ReadDir(source)
	if err != nil || len(after) != len(before) {
		t.Fatalf("真实目录必须原封不动: %d -> %d (%v)", len(before), len(after), err)
	}
}
```

- [ ] **Step 2: 验证默认跳过**

Run: `go test -count=1 -run TestProbeQuarantineRealCaptureSpoolCopy -v ./internal/usage/realtime/`
Expected: `--- SKIP`（未设 env）

- [ ] **Step 3: 真机副本运行并贴输出**

Run: `VIBEONE_PROBE_WAL_QUARANTINE=1 go test -count=1 -run '^TestProbeQuarantineRealCaptureSpoolCopy$' -v ./internal/usage/realtime/`
Expected: PASS，日志里有隔离组数与字节数。把完整输出贴进交付说明（common-mistakes：env-gated 探针不跑 = 不存在）。

- [ ] **Step 4: 跑完整验证基线**

```bash
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/ ./internal/usage/realtime/ ./internal/appdata/
cd frontend && npm run build && npm test
git diff --check
```

Expected: 全部通过（前端未改动，只为基线完整性跑一次）

- [ ] **Step 5: 回写 spec 并交付**

在 `docs/spec/common-mistakes.md` 的「Usage 历史采集」一节追加：

```markdown
### schema 防护只考虑「目录放错」，没考虑升版与改名

- **现象**：capture-spool 里残留一份用旧 schema 写的 `.wal` + `.state`，`OpenCaptureSpool` 直接失败。四个打开方（relay worker、gap sink、RealtimeHook、每代 OTel）全部起不来；`RealtimeHook` 的失败还会让 `startComponents` 整体中止，整个用量页不可用。
- **根因**：`ErrSchemaMismatch` 被刻意排除在坏尾隔离之外，用来防止 capture 与 fanout 打开对方的目录。防的是「放错」，没考虑「同一个 spool 的 schema 变了」。
- **规则**：schema 不匹配要分两种。命中兄弟 spool 的 schema 仍然 fail-closed；未知 schema 整组 rename 进 `quarantine/`，只挪不删，隔离区有独立上限并从 spool 预算里剔除（否则隔离字节不可回收，最终把采集额度吃光）。
- **降级**：捕获打不开不得让整个用量运行时起不来——`RealtimeHook` 降级启动并后台退避重试，健康字段用数值（`captureQuarantinedGroups` / `captureQuarantinedBytes` / `captureSpoolUnavailableSince`），因为各层清洗器只改字符串。
- **反直觉**：`quarantineReserve()` 这个名字指的是「留给隔离与 state 的物理上限」，不是隔离区配额；隔离区上限要另设常量。
```

---

## 自查

**Spec 覆盖：** §4.1 判定 → Task 1/3；动作与入口 → Task 3；有界 → Task 4；统计 → Task 5；混合文件与悬空 put → Task 6；§4.2 降级与重试 → Task 9；健康字段 → Task 8；relay 侧与日志 cause → Task 10；§5 测试 → Task 1–7、9、10；§6 验证 → Task 11。

**已知偏离（实现时照此执行，不要按 spec 原文）：**
1. manifest 不记录帧数：数帧要读完整文件，会把打开变成 O(数据量)，与「打开不得做与数据量成正比的工作」冲突。只记文件名与字节数。
2. 日志不在 `realtime` 包里打：该包不导入 `logger`。改为包级 `SetQuarantineObserver`，由 `internal/app` 注册后写 `app.log`。
3. 隔离区平铺命名 `schema-<uuid>--<原文件名>` 与 `schema-<uuid>.manifest.json`（spec 已确认此项）。
