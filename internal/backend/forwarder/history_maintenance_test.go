package forwarder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 属主(backend.Host)在 Stop 时取消维护。开工前就被取消的维护不能再碰磁盘,连 MkdirAll 都不行:
// 退出流程或测试的 TempDir 清理此时可能正在删这棵目录,重建出来就是 directory not empty。
func TestRunHistoryMaintenanceDoesNothingWhenCancelled(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := RunHistoryMaintenance(ctx, historyRoot); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunHistoryMaintenance() error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(historyRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("已取消的维护不应创建 history 目录, stat err = %v", err)
	}
}

// 开工后才被取消:在下一个条目之前停手并释放锁,不再继续清理。
func TestRunHistoryMaintenanceStopsBetweenEntriesWhenCancelled(t *testing.T) {
	historyRoot := t.TempDir()
	legacy := filepath.Join(historyRoot, "legacy.json")
	if err := os.WriteFile(legacy, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	ctx := &cancelAfterChecks{Context: context.Background(), remaining: 1}

	if err := RunHistoryMaintenance(ctx, historyRoot); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunHistoryMaintenance() error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("取消之后不应继续清理: %v", err)
	}
	if _, err := os.Stat(filepath.Join(historyRoot, historyMaintenanceLockName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("取消退出时应释放锁文件, stat err = %v", err)
	}
}

// cancelAfterChecks 前 remaining 次 Err() 报告未取消,之后报告已取消:模拟维护开工后才被 Stop 取消。
type cancelAfterChecks struct {
	context.Context
	remaining int
}

func (ctx *cancelAfterChecks) Err() error {
	if ctx.remaining > 0 {
		ctx.remaining--
		return nil
	}
	return context.Canceled
}
