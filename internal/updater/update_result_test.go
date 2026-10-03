package updater

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 回执是一次性的：读过就必须删掉，否则每次启动都会重复报同一个陈年失败。
func TestPreviousUpdateResultIsReadThenCleared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-result.json")
	payload := `{"from":"1.0.0","to":"1.1.0","status":"failed","error":"boom","at":"2026-09-09T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	result, ok := consumeUpdateResult(path)
	if !ok || result.Status != "failed" || result.Error != "boom" || result.To != "1.1.0" {
		t.Fatalf("consumeUpdateResult() = %+v, %v", result, ok)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat after consume = %v, want the result to be cleared", err)
	}
	if _, ok := consumeUpdateResult(path); ok {
		t.Fatal("a consumed result must not be reported twice")
	}

	// 没有回执时是安静的常态路径，不能报错也不能留下文件。
	manager := &Manager{}
	manager.reportPreviousUpdate(path)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat after report = %v", err)
	}
}
