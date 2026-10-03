package app

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage/realtime"
	"github.com/google/uuid"
)

// writeForeignCaptureFile 在 capture spool 根目录摆一个用「改名前的 schema」写的文件。
// 这里手写帧格式而不是复用 realtime 的内部编码器:那些都是包内未导出的。
func writeForeignCaptureFile(t *testing.T, path, schema string, record any) {
	t.Helper()
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{"schema": schema, "record": json.RawMessage(body)})
	if err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, 4+len(payload)+4)
	binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
	copy(frame[4:], payload)
	binary.BigEndian.PutUint32(frame[4+len(payload):], crc32.ChecksumIEEE(payload))
	if err := os.WriteFile(path, frame, 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeRelayProducerState 造一份 reserved > durable 的 relay 生产者状态:重启潜在丢失,
// PrepareRelayRealtime 会因此在装配阶段就往 capture spool 写一条 gap —— 正是改名后
// capture spool fail-closed 时最先炸掉的那条路径。
func writeRelayProducerState(t *testing.T) {
	t.Helper()
	path, err := appdata.UsageProducerStatePath("vibeone-relay")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	state := map[string]any{"producer_id": uuid.NewString(), "reserved_high": 12, "durably_spooled": 4}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// spec §5 的端到端用例:临时 HOME 里放一组外来 schema 的 capture 文件 + reserved > durable
// 的 relay 生产者状态,生产装配 newDesktopUsage 必须成功 —— 隔离之前这里是整条链最先失败
// 的地方(gap 写不进去 → 准备失败 → observer 为 nil,relay 捕获静默失效)。
func TestDesktopUsageAssemblesOverForeignCaptureSpool(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "vo-fs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	root := appdata.UsageCaptureSpoolRootPath()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	const foreignSchema = "example.usage.capture/v0"
	writeForeignCaptureFile(t, filepath.Join(root, "00000000000000000239.wal"), foreignSchema,
		map[string]any{"envelope": map[string]any{}, "crc32": 0})
	writeForeignCaptureFile(t, filepath.Join(root, "00000000000000017456.state"),
		foreignSchema+"/state-v1", map[string]any{"kind": "reset"})
	writeRelayProducerState(t)

	desktop, err := newDesktopUsage(DesktopUsageConfig{}, desktopUsageDependencies{})
	if err != nil {
		t.Fatalf("production desktop usage assembly must survive a foreign capture spool: %v", err)
	}
	if desktop.RelayHook() == nil || desktop.ProxyOption() == nil || desktop.RelayHealth() == nil {
		t.Fatalf("relay capture graph is incomplete: hook=%v option=%v health=%v",
			desktop.RelayHook() != nil, desktop.ProxyOption() != nil, desktop.RelayHealth() != nil)
	}
	assertForeignSpoolQuarantinedWithGap(t, root)
}

func assertForeignSpoolQuarantinedWithGap(t *testing.T, root string) {
	t.Helper()
	stats, err := realtime.CaptureQuarantineStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Groups != 1 || stats.Bytes == 0 {
		t.Fatalf("quarantine stats = %+v, want the foreign group", stats)
	}
	for _, name := range []string{"00000000000000000239.wal", "00000000000000017456.state"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("foreign file %s must leave the spool root: %v", name, err)
		}
	}
	spool, err := realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatalf("capture spool must reopen: %v", err)
	}
	defer spool.Close()
	pending, err := spool.PendingCount()
	if err != nil {
		t.Fatal(err)
	}
	if pending == 0 {
		t.Fatal("the relay restart gap must be durably spooled through the quarantined spool")
	}
	if err := spool.Replay(context.Background(), func(context.Context, realtime.CaptureEnvelope) error {
		return nil
	}); err != nil {
		t.Fatalf("replay after quarantine: %v", err)
	}
}
