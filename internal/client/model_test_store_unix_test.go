//go:build !windows

package client

import (
	"os"
	"testing"
	"time"
)

// 落盘文件只给本人读写;已存在的宽权限文件被整体替换后同样收紧。
func TestModelTestStoreFileMode0600(t *testing.T) {
	store, path := newTestModelTestStore(t)
	writeStoreFile(t, path, "{}")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	store.record(storeSample("a", ModelAdapterTestStatusSuccess, time.Minute), "")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
}
