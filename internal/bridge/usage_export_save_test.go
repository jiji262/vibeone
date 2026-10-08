package bridge

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

const exportStubFilename = "vibeone-usage-20261008-101010.csv"

// exportClientStub 按固定页长分页返回一份导出内容;failAt 指定某个偏移读失败。
type exportClientStub struct {
	bridgeClientStub
	mu        sync.Mutex
	content   []byte
	id        string
	pageBytes int64
	failAt    map[int64]error
	queries   []usage.ArtifactQuery
}

func newExportClientStub(content []byte, pageBytes int64) *exportClientStub {
	return &exportClientStub{content: content, id: usage.ComputeArtifactID(content), pageBytes: pageBytes}
}

func (stub *exportClientStub) GetArtifact(ctx context.Context, query usage.ArtifactQuery) (usage.ArtifactContent, error) {
	if err := ctx.Err(); err != nil {
		return usage.ArtifactContent{}, err
	}
	stub.mu.Lock()
	stub.queries = append(stub.queries, query)
	stub.mu.Unlock()
	if err := stub.failAt[query.Offset]; err != nil {
		return usage.ArtifactContent{}, err
	}
	total := int64(len(stub.content))
	end := min(query.Offset+stub.pageBytes, total)
	return usage.ArtifactContent{
		Artifact: usage.Artifact{ID: stub.id, Filename: exportStubFilename, SizeBytes: total},
		Content:  bytes.Clone(stub.content[query.Offset:end]), Offset: query.Offset,
		TotalBytes: total, Truncated: end < total,
	}, nil
}

func (stub *exportClientStub) queryCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return len(stub.queries)
}

// fakeSaveDialog 记录收到的建议文件名,返回固定路径(空串表示用户取消)。
type fakeSaveDialog struct {
	path      string
	delay     time.Duration
	err       error
	filenames []string
}

func (dialog *fakeSaveDialog) prompt(filename string) (string, error) {
	dialog.filenames = append(dialog.filenames, filename)
	time.Sleep(dialog.delay)
	return dialog.path, dialog.err
}

func newExportBridge(t *testing.T, client UsageAgentClient, dialog *fakeSaveDialog, options UsageServiceConfig) *UsageService {
	t.Helper()
	options.SaveDialog = dialog.prompt
	return newBridgeForTest(t, client, &agentControlStub{}, options)
}

func exportFixture() []byte {
	return []byte("entity_type,id,session_id,source,model,project,started_at,ended_at,tokens\n" +
		"session,s1,,claude-code,claude-x,proj,2026-10-01T00:00:00Z,2026-10-01T00:01:00Z,42\n" +
		"request,r1,s1,claude-code,claude-x,,2026-10-01T00:00:00Z,2026-10-01T00:00:30Z,42\n")
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// 路径只能来自 Go 侧的系统保存框:方法唯一的参数是导出文件标识,webview 传不进路径。
func TestSaveUsageExportSignatureHasNoPathParam(t *testing.T) {
	method, ok := reflect.TypeOf((*UsageService)(nil)).MethodByName("SaveUsageExport")
	if !ok {
		t.Fatal("UsageService 缺少 SaveUsageExport")
	}
	signature := method.Type
	if signature.NumIn() != 2 || signature.In(1).Kind() != reflect.String {
		t.Fatalf("SaveUsageExport 参数 = %v, 只允许一个导出文件标识", signature)
	}
	errorType := reflect.TypeOf((*error)(nil)).Elem()
	if signature.NumOut() != 2 || signature.Out(0).Kind() != reflect.String || signature.Out(1) != errorType {
		t.Fatalf("SaveUsageExport 返回值 = %v, 想要 (string, error)", signature)
	}
}

// 标识不是 sha256 artifact ID(例如被塞进一个路径)时,不弹框、不读内容、不写文件。
func TestSaveUsageExportRejectsNonArtifactIDBeforeDialog(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"", filepath.Join(dir, "evil.csv"), "../../evil.csv", "sha256:ABC"} {
		client := newExportClientStub(exportFixture(), 1<<20)
		dialog := &fakeSaveDialog{path: filepath.Join(dir, "out.csv")}
		service := newExportBridge(t, client, dialog, UsageServiceConfig{})
		path, err := service.SaveUsageExport(id)
		if err == nil || path != "" {
			t.Fatalf("SaveUsageExport(%q) = %q, %v; 想要拒绝", id, path, err)
		}
		if len(dialog.filenames) != 0 || client.queryCount() != 0 {
			t.Fatalf("SaveUsageExport(%q) 弹框 %d 次、读内容 %d 次", id, len(dialog.filenames), client.queryCount())
		}
	}
	if names := dirEntries(t, dir); len(names) != 0 {
		t.Fatalf("被拒的导出写出了文件: %v", names)
	}
}

// 用户在保存框里取消:返回空串且不报错,任何目录都不出现文件。
func TestSaveUsageExportCancelledWritesNothing(t *testing.T) {
	client := newExportClientStub(exportFixture(), 16)
	dialog := &fakeSaveDialog{path: ""}
	service := newExportBridge(t, client, dialog, UsageServiceConfig{})
	before := dirEntries(t, ".")
	path, err := service.SaveUsageExport(client.id)
	if err != nil || path != "" {
		t.Fatalf("取消后 = %q, %v; 想要空串且无错误", path, err)
	}
	if !reflect.DeepEqual(dialog.filenames, []string{exportStubFilename}) {
		t.Fatalf("保存框收到的建议文件名 = %v", dialog.filenames)
	}
	if after := dirEntries(t, "."); !reflect.DeepEqual(before, after) {
		t.Fatalf("取消后当前目录多出文件: before=%v after=%v", before, after)
	}
}

// 多页内容按顺序写进目标目录下的临时文件,校验后 rename;覆盖已有文件时权限同样收紧到 0600。
func TestSaveUsageExportStreamsAllPagesAtomically0600(t *testing.T) {
	content := exportFixture()
	client := newExportClientStub(content, 17)
	dir := t.TempDir()
	target := filepath.Join(dir, "usage.csv")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	service := newExportBridge(t, client, &fakeSaveDialog{path: target}, UsageServiceConfig{})
	path, err := service.SaveUsageExport(client.id)
	if err != nil || path != target {
		t.Fatalf("SaveUsageExport = %q, %v", path, err)
	}
	written, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(written, content) {
		t.Fatalf("写出的内容与导出不一致: %q err=%v", written, err)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("导出文件权限 = %v, err=%v; 想要 0600", info.Mode().Perm(), err)
	}
	if want := (int(len(content)) + 16) / 17; client.queryCount() != want {
		t.Fatalf("分页读取 %d 次, 想要 %d 次(每页恰好一次)", client.queryCount(), want)
	}
	if names := dirEntries(t, dir); !reflect.DeepEqual(names, []string{"usage.csv"}) {
		t.Fatalf("目标目录残留临时文件: %v", names)
	}
}

// 中途读失败:报错,已有文件原样保留,临时文件清掉。
func TestSaveUsageExportFailureKeepsExistingFileAndCleansTemp(t *testing.T) {
	client := newExportClientStub(exportFixture(), 17)
	client.failAt = map[int64]error{34: errors.New("artifact read failed")}
	dir := t.TempDir()
	target := filepath.Join(dir, "usage.csv")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := newExportBridge(t, client, &fakeSaveDialog{path: target}, UsageServiceConfig{})
	if path, err := service.SaveUsageExport(client.id); err == nil || path != "" {
		t.Fatalf("读失败时 = %q, %v; 想要报错", path, err)
	}
	if kept, _ := os.ReadFile(target); string(kept) != "old" {
		t.Fatalf("失败的导出改动了已有文件: %q", kept)
	}
	if names := dirEntries(t, dir); !reflect.DeepEqual(names, []string{"usage.csv"}) {
		t.Fatalf("失败后残留临时文件: %v", names)
	}
}

// 读回的内容与导出文件标识(内容的 sha256)对不上时拒绝落盘。
func TestSaveUsageExportRejectsContentThatDoesNotMatchArtifactID(t *testing.T) {
	client := newExportClientStub(exportFixture(), 17)
	client.id = usage.ComputeArtifactID([]byte("something else"))
	dir := t.TempDir()
	target := filepath.Join(dir, "usage.csv")
	service := newExportBridge(t, client, &fakeSaveDialog{path: target}, UsageServiceConfig{})
	if path, err := service.SaveUsageExport(client.id); err == nil || path != "" {
		t.Fatalf("内容不符时 = %q, %v; 想要报错", path, err)
	}
	if names := dirEntries(t, dir); len(names) != 0 {
		t.Fatalf("内容不符时写出了文件: %v", names)
	}
}

// 保存框阻塞到用户关闭为止:用户挑目录比 bridge 预算久,导出照样成功。
func TestSaveUsageExportDialogSlowerThanBudgetStillSucceeds(t *testing.T) {
	const budget = 200 * time.Millisecond
	content := exportFixture()
	client := newExportClientStub(content, 17)
	target := filepath.Join(t.TempDir(), "usage.csv")
	dialog := &fakeSaveDialog{path: target, delay: 5 * budget / 2}
	service := newExportBridge(t, client, dialog, UsageServiceConfig{QueryTimeout: budget, MutationTimeout: budget})
	path, err := service.SaveUsageExport(client.id)
	if err != nil || path != target {
		t.Fatalf("保存框耗时超过预算后 = %q, %v", path, err)
	}
	if written, _ := os.ReadFile(target); !bytes.Equal(written, content) {
		t.Fatalf("写出的内容不完整: %q", written)
	}
}

// 保存框本身打不开时如实报错,不写文件。
func TestSaveUsageExportReportsDialogFailure(t *testing.T) {
	client := newExportClientStub(exportFixture(), 1<<20)
	service := newExportBridge(t, client, &fakeSaveDialog{err: errors.New("no window")}, UsageServiceConfig{})
	if _, err := service.SaveUsageExport(client.id); err == nil || !strings.Contains(err.Error(), "no window") {
		t.Fatalf("保存框失败时 err=%v", err)
	}
}
