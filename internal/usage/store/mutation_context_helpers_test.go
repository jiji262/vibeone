package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// mutationDeadline 只服务「必须超时」:前置条件就绪后才开始计时,此时调用应停在全局锁上,
// 到期后必须带 DeadlineExceeded 返回。「必须完成」方向的等待一律用 hangGuardTimeout。
const mutationDeadline = 100 * time.Millisecond

func assertCanceledMutation(t *testing.T, call func(context.Context) error) {
	t.Helper()
	assertCanceledMutationAfter(t, call, func() {})
}

func assertCanceledMutationAfter(t *testing.T, call func(context.Context) error, beforeCancel func()) {
	t.Helper()
	usageMutationMu.Lock()
	locked := true
	defer func() {
		if locked {
			usageMutationMu.Unlock()
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	// beforeCancel 失败时先取消再放锁,免得遗留的调用拿着活 ctx 写入
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- call(ctx) }()
	beforeCancel()
	cancel()
	err, returned := waitMutationResult(result)
	usageMutationMu.Unlock()
	locked = false
	if !returned {
		var completed bool
		err, completed = waitMutationResult(result)
		if !completed {
			t.Fatal("canceled mutation did not terminate after lock release")
		}
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("canceled mutation error = %v", err)
	}
	if !returned {
		t.Errorf("canceled mutation did not return within %s while the global mutation lock was held", hangGuardTimeout)
	}
}

// assertCanceledAtLockWait 等调用停在全局锁上再取消,确定性地走 LockContext 的 ctx.Done() 分支;
// 直接取消时调用多半还没启动,只会被入口的 ctx.Err() 挡下。前提:被测入口拿锁前不取 Done()。
func assertCanceledAtLockWait(t *testing.T, call func(context.Context) error) {
	t.Helper()
	waiting := make(chan struct{})
	assertCanceledMutationAfter(t, func(ctx context.Context) error {
		return call(&lockWaitContext{Context: ctx, waiting: waiting})
	}, func() {
		t.Helper()
		waitMutationSignal(t, waiting, "mutation lock wait")
	})
}

func assertMutationDeadlineAfter(t *testing.T, call func(context.Context) error, beforeDeadline func()) {
	t.Helper()
	usageMutationMu.Lock()
	locked := true
	defer func() {
		if locked {
			usageMutationMu.Unlock()
		}
	}()
	ctx := newExpiringContext()
	defer ctx.expire()
	result := make(chan error, 1)
	go func() { result <- call(ctx) }()
	beforeDeadline()
	// 前置条件就绪后才计时:锁外准备再慢也不会被 deadline 提前打断
	timer := time.AfterFunc(mutationDeadline, ctx.expire)
	defer timer.Stop()
	err, returned := waitMutationResult(result)
	usageMutationMu.Unlock()
	locked = false
	if !returned {
		var completed bool
		err, completed = waitMutationResult(result)
		if !completed {
			t.Fatal("deadline mutation did not terminate after lock release")
		}
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline mutation error = %v", err)
	}
	if !returned {
		t.Errorf("deadline mutation did not return within %s while the global mutation lock was held", hangGuardTimeout)
	}
}

func waitMutationResult(result <-chan error) (error, bool) {
	select {
	case err := <-result:
		return err, true
	case <-time.After(hangGuardTimeout):
		return nil, false
	}
}

func waitMutationSignal(t *testing.T, signal <-chan struct{}, stage string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(hangGuardTimeout):
		t.Fatalf("mutation did not reach %s within %s", stage, hangGuardTimeout)
	}
}

func assertTablesEmpty(t *testing.T, db *Store, tables ...string) {
	t.Helper()
	for _, table := range tables {
		if got := rowCount(t, db, table); got != 0 {
			t.Errorf("canceled mutation left %d rows in %s", got, table)
		}
	}
}

func assertNoCASFiles(t *testing.T) {
	t.Helper()
	assertNoRegularFiles(t, appdata.UsageBlobsRootPath(), "CAS")
}

func assertNoUsageFiles(t *testing.T) {
	t.Helper()
	assertNoCASFiles(t)
	assertNoRegularFiles(t, appdata.UsageTempRootPath(), "temporary usage")
}

func assertNoRegularFiles(t *testing.T, root, label string) {
	t.Helper()
	files := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			files = append(files, path)
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Errorf("canceled mutation left %s files: %v", label, files)
	}
}

type eofSignalReader struct {
	reader *bytes.Reader
	eof    chan struct{}
	once   sync.Once
}

func newEOFSignalReader(content []byte) *eofSignalReader {
	return &eofSignalReader{reader: bytes.NewReader(content), eof: make(chan struct{})}
}

func (reader *eofSignalReader) Read(buffer []byte) (int, error) {
	count, err := reader.reader.Read(buffer)
	if errors.Is(err, io.EOF) {
		reader.once.Do(func() { close(reader.eof) })
	}
	return count, err
}

// lockWaitContext 第一次被取 Done() 时关闭 waiting。被测入口拿锁前只调 Err(),所以第一次
// Done() 来自 LockContext 的 select,说明调用已停在全局锁上。将来锁前若也取 Done(),
// 信号会提前到达:测试退回概率覆盖,但不会误报。
type lockWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (ctx *lockWaitContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

// expiringContext 由测试决定何时到期:到期前 Err() 为 nil,到期后为 DeadlineExceeded。
// WithTimeout 一创建就开始计时;它可以等前置条件就绪后再计时。
type expiringContext struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func newExpiringContext() *expiringContext {
	return &expiringContext{Context: context.Background(), done: make(chan struct{})}
}

func (ctx *expiringContext) Done() <-chan struct{} { return ctx.done }

func (ctx *expiringContext) Err() error {
	select {
	case <-ctx.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (ctx *expiringContext) expire() { ctx.once.Do(func() { close(ctx.done) }) }
