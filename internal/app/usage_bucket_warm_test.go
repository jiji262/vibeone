package app

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/logger"
	"cursor/internal/usage/store"
)

const (
	// warmShutdownTimeout 只是挂起守卫:预热被叫停后应立即退出。
	warmShutdownTimeout = 10 * time.Second
	// warmStackPoll 是轮询 goroutine 栈的间隔,不是断言预算。
	warmStackPoll = time.Millisecond
	// warmStackDumpBytes 足够容纳测试进程全部 goroutine 栈。
	warmStackDumpBytes = 1 << 20
	// bucketWarmFailurePrefix 只截获预热自己的故障日志,不受其他测试干扰。
	bucketWarmFailurePrefix = "用量桶缓存预热失败"
)

type capturedErrorLogs struct {
	mu    sync.Mutex
	lines []string
}

func (logs *capturedErrorLogs) Enabled(context.Context, slog.Level) bool { return true }
func (logs *capturedErrorLogs) WithAttrs([]slog.Attr) slog.Handler       { return logs }
func (logs *capturedErrorLogs) WithGroup(string) slog.Handler            { return logs }

func (logs *capturedErrorLogs) Handle(_ context.Context, record slog.Record) error {
	if record.Level >= slog.LevelError && strings.HasPrefix(record.Message, bucketWarmFailurePrefix) {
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

// 关停时预热必须先退出、owner 才关库。另一连接占住 SQLite 写锁,预热卡在
// BEGIN IMMEDIATE 的 busy 等待里(它不理会 interrupt);Shutdown 必须等到它退出,
// 在预热还没结束时就返回即判失败。全程用栈握手,不靠睡眠排序。
func TestBucketWarmHookShutdownWaitsForWarmToExit(t *testing.T) {
	t.Setenv("TZ", "Asia/Shanghai")
	path := filepath.Join(t.TempDir(), "usage.db")
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	release := holdSQLiteWriteLock(t, path)
	hook := &bucketWarmHook{store: db}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitForGoroutineStack(t, stackWait{what: "预热卡在 BeginTx", match: func(stack string) bool {
		return strings.Contains(stack, "(*Store).ensureBucketCache(") && strings.Contains(stack, "(*DB).BeginTx(")
	}})
	db.CancelBackgroundWork()
	ctx, cancel := context.WithTimeout(context.Background(), warmShutdownTimeout)
	defer cancel()
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- hook.Shutdown(ctx) }()
	waitForGoroutineStack(t, stackWait{what: "Shutdown 停在等预热退出", match: func(stack string) bool {
		return strings.Contains(stack, "(*bucketWarmHook).Shutdown(")
	}, returned: shutdownDone})
	release()
	if err := <-shutdownDone; err != nil || ctx.Err() != nil {
		t.Fatalf("Shutdown err=%v ctx=%v", err, ctx.Err())
	}
	select {
	case <-hook.done:
	default:
		t.Fatal("Shutdown 返回时预热仍在跑")
	}
}

// holdSQLiteWriteLock 用另一个连接执行 BEGIN IMMEDIATE 占住写锁,返回放锁函数。
func holdSQLiteWriteLock(t *testing.T, path string) func() {
	t.Helper()
	other, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	conn, err := other.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
			_ = conn.Close()
		})
	}
	t.Cleanup(release)
	return release
}

// stackWait 描述要等的 goroutine 栈;returned 非空时,它若先返回说明被等的调用
// 没有阻塞,直接判失败。
type stackWait struct {
	what     string
	match    func(string) bool
	returned <-chan error
}

// waitForGoroutineStack 轮询全部 goroutine 栈直到有一个满足 wait.match。
func waitForGoroutineStack(t *testing.T, wait stackWait) {
	t.Helper()
	what, match, returned := wait.what, wait.match, wait.returned
	deadline := time.After(warmShutdownTimeout)
	buf := make([]byte, warmStackDumpBytes)
	for {
		for _, stack := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if match(stack) {
				return
			}
		}
		select {
		case err := <-returned:
			t.Fatalf("等待「%s」时调用已提前返回(err=%v),没有等预热退出", what, err)
		case <-deadline:
			t.Fatalf("%s 内没有等到「%s」", warmShutdownTimeout, what)
		case <-time.After(warmStackPoll):
		}
	}
}
