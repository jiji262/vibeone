package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"cursor/internal/logger"
	"cursor/internal/usage/store"
)

// warmShutdownTimeout 只是挂起守卫:预热被叫停后应立即退出。
const warmShutdownTimeout = 10 * time.Second

type capturedErrorLogs struct {
	mu    sync.Mutex
	lines []string
}

func (logs *capturedErrorLogs) Enabled(context.Context, slog.Level) bool { return true }
func (logs *capturedErrorLogs) WithAttrs([]slog.Attr) slog.Handler       { return logs }
func (logs *capturedErrorLogs) WithGroup(string) slog.Handler            { return logs }

func (logs *capturedErrorLogs) Handle(_ context.Context, record slog.Record) error {
	if record.Level >= slog.LevelError {
		logs.mu.Lock()
		logs.lines = append(logs.lines, record.Message)
		logs.mu.Unlock()
	}
	return nil
}

func (logs *capturedErrorLogs) snapshot() []string {
	logs.mu.Lock()
	defer logs.mu.Unlock()
	return slices.Clone(logs.lines)
}

// captureErrorLogs 先让 logger 完成一次性初始化,再把默认 slog 换成内存记录。
func captureErrorLogs(t *testing.T) *capturedErrorLogs {
	t.Helper()
	logger.Init()
	previous := slog.Default()
	logs := &capturedErrorLogs{}
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return logs
}

// 关停一开始 store 的后台工作就被叫停,预热构建因此返回取消。这是正常退出,
// 不是故障:每次在冷缓存预热时退出都写一条 ERR,会把 app.log 里的真问题淹掉。
func TestBucketWarmHookStaysQuietWhenStoreWorkIsCancelledAtShutdown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TZ", "Asia/Shanghai")
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	logs := captureErrorLogs(t)
	db.CancelBackgroundWork()
	hook := &bucketWarmHook{store: db}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 真实关停里,叫停 store 之后还要关 IPC server、停 scheduler,几秒后才轮到
	// 这个 hook 的 Shutdown;预热早已自行结束。先等它结束再关停,复现这个时序。
	select {
	case <-hook.done:
	case <-time.After(warmShutdownTimeout):
		t.Fatalf("store 已被叫停,预热 %s 内仍未结束", warmShutdownTimeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), warmShutdownTimeout)
	defer cancel()
	if err := hook.Shutdown(ctx); err != nil || ctx.Err() != nil {
		t.Fatalf("预热 hook 关停 err=%v ctx=%v", err, ctx.Err())
	}
	if got := logs.snapshot(); len(got) != 0 {
		t.Fatalf("关停叫停导致的取消被记成故障: %q", got)
	}
}
