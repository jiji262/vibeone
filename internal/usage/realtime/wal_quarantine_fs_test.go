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
