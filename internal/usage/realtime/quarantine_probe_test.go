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
