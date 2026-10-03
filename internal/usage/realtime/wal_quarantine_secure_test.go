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
