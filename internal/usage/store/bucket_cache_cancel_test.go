package store

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

const (
	// goroutineStackPoll 是轮询间隔,不是断言预算。
	goroutineStackPoll = time.Millisecond
	// goroutineDumpBytes 足够容纳测试进程全部 goroutine 栈。
	goroutineDumpBytes = 1 << 20
	// afterFuncCallbackCreator 是 context.AfterFunc 回调 goroutine 的创建者。
	afterFuncCallbackCreator = "created by context.(*afterFuncCtx).cancel"
)

// 首次建桶缓存用自己的预算,不跟随调用方的查询 deadline;但调用方的主动取消
// (应用退出)必须仍能把它叫停。入口检查之后才取消、构建正停在全局写锁上时,
// 取消必须透传过去,而不是等拿到锁再把整库重建跑完。
func TestBucketCacheBuildForwardsCallerCancelWhileParkedOnLock(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	call := func(ctx context.Context) error { return db.ensureBucketCache(ctx, "UTC", "cancel-parked-v1") }
	assertCanceledMutationAfter(t, call, func() { waitParkedOnMutationLock(t, "ensureBucketCache") })
	assertTablesEmpty(t, db, "bucket_cache_timezones", "usage_buckets")
}

// 反方向:查询 deadline 到期不是主动取消,不得透传。构建停在锁上时 deadline 到期,
// 等 AfterFunc 回调全部跑完再放锁——透传过的话构建 ctx 此时已经结束,LockContext
// 只可能返回错误,结论与调度快慢无关。
func TestBucketCacheBuildIgnoresCallerDeadlineWhileParkedOnLock(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx := newManualDeadlineContext()
	usageMutationMu.Lock()
	locked := true
	defer func() {
		if locked {
			usageMutationMu.Unlock()
		}
	}()
	result := make(chan error, 1)
	go func() { result <- db.ensureBucketCache(ctx, "UTC", "deadline-parked-v1") }()
	waitParkedOnMutationLock(t, "ensureBucketCache")
	ctx.expire()
	waitAfterFuncCallbacksDone(t)
	usageMutationMu.Unlock()
	locked = false
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("查询 deadline 到期后构建被中断: %v", err)
		}
	case <-time.After(hangGuardTimeout):
		t.Fatalf("放锁 %s 后构建仍未完成", hangGuardTimeout)
	}
	if got := rowCount(t, db, "bucket_cache_timezones"); got != 1 {
		t.Fatalf("bucket_cache_timezones 行数 = %d,期望 1", got)
	}
}

// 冷缓存时 dashboard 的 15 秒查询 deadline 总比 30~40 秒的构建先到期;到期之后
// 调用方 ctx 的 Err 恒为 DeadlineExceeded,应用退出再取消它也传不进来。关库
// (应用退出)必须自己就能叫停构建,而不是等它拿到锁把整库重建跑完。
func TestBucketCacheBuildStopsWhenStoreClosesAfterCallerDeadline(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx := newManualDeadlineContext()
	usageMutationMu.Lock()
	defer usageMutationMu.Unlock()
	result := make(chan error, 1)
	go func() { result <- db.ensureBucketCache(ctx, "UTC", "close-parked-v1") }()
	waitParkedOnMutationLock(t, "ensureBucketCache")
	ctx.expire()
	waitAfterFuncCallbacksDone(t)
	closed := make(chan error, 1)
	go func() { closed <- db.Close() }()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("关库后构建返回 %v,期望 context.Canceled", err)
		}
	case <-time.After(hangGuardTimeout):
		t.Fatalf("关库 %s 后构建仍停在全局写锁上", hangGuardTimeout)
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(hangGuardTimeout):
		t.Fatalf("Store.Close %s 内没有返回", hangGuardTimeout)
	}
}

// manualDeadlineContext 是测试自控的查询 deadline:expire 之前不过期,expire 时
// 同步派发已登记的回调。它实现 context 的 afterFuncer 钩子,context.AfterFunc
// 就不会另起 goroutine 去盯 Done,expire 返回时回调 goroutine 一定已经建好。
// Deadline() 沿用 Background 的「没有 deadline」:store 不读 Deadline,只看 Err。
type manualDeadlineContext struct {
	context.Context
	done      chan struct{}
	mu        sync.Mutex
	callbacks map[int]func()
	next      int
}

func newManualDeadlineContext() *manualDeadlineContext {
	return &manualDeadlineContext{Context: context.Background(), done: make(chan struct{}),
		callbacks: map[int]func(){}}
}

func (ctx *manualDeadlineContext) Done() <-chan struct{} { return ctx.done }

func (ctx *manualDeadlineContext) Err() error {
	select {
	case <-ctx.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (ctx *manualDeadlineContext) AfterFunc(f func()) func() bool {
	ctx.mu.Lock()
	defer ctx.mu.Unlock()
	if ctx.callbacks == nil { // 已过期:按约定立即调度
		go f()
		return func() bool { return false }
	}
	id := ctx.next
	ctx.next++
	ctx.callbacks[id] = f
	return func() bool {
		ctx.mu.Lock()
		defer ctx.mu.Unlock()
		_, pending := ctx.callbacks[id]
		delete(ctx.callbacks, id)
		return pending
	}
}

func (ctx *manualDeadlineContext) expire() {
	ctx.mu.Lock()
	close(ctx.done)
	pending := ctx.callbacks
	ctx.callbacks = nil
	ctx.mu.Unlock()
	for _, f := range pending {
		f()
	}
}

// waitParkedOnMutationLock 等到某个 goroutine 经 Store.<function> 停在
// usageMutationMu.LockContext 上。不先确认停在锁上,取消多半落在入口的
// ctx.Err() 检查,测到的就不是「透传」这条路径。
func waitParkedOnMutationLock(t *testing.T, function string) {
	t.Helper()
	waitForGoroutineStacks(t, function+" to reach the usage mutation lock", func(stacks []string) bool {
		for _, stack := range stacks {
			if strings.Contains(stack, "(*mutationLock).LockContext(") &&
				strings.Contains(stack, "(*Store)."+function+"(") {
				return true
			}
		}
		return false
	})
}

// waitAfterFuncCallbacksDone 等到 context.AfterFunc 派发出去的回调全部跑完。
func waitAfterFuncCallbacksDone(t *testing.T) {
	t.Helper()
	waitForGoroutineStacks(t, "context.AfterFunc callbacks to finish", func(stacks []string) bool {
		for _, stack := range stacks {
			if strings.Contains(stack, afterFuncCallbackCreator) {
				return false
			}
		}
		return true
	})
}

func waitForGoroutineStacks(t *testing.T, what string, done func([]string) bool) {
	t.Helper()
	deadline := time.After(hangGuardTimeout)
	buf := make([]byte, goroutineDumpBytes)
	for !done(strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n")) {
		select {
		case <-deadline:
			t.Fatalf("timed out after %s waiting for %s", hangGuardTimeout, what)
		case <-time.After(goroutineStackPoll):
		}
	}
}

// 关停一开始就要叫停后台工作(首次建桶会占住全局写锁),不能等到最后关库;
// 叫停之后库必须照常可写——后面的关停步骤还要写扫描结果。
func TestCancelBackgroundWorkStopsParkedBuildAndKeepsStoreWritable(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx := newManualDeadlineContext()
	usageMutationMu.Lock()
	locked := true
	defer func() {
		if locked {
			usageMutationMu.Unlock()
		}
	}()
	result := make(chan error, 1)
	go func() { result <- db.ensureBucketCache(ctx, "UTC", "quiesce-parked-v1") }()
	waitParkedOnMutationLock(t, "ensureBucketCache")
	ctx.expire()
	waitAfterFuncCallbacksDone(t)
	db.CancelBackgroundWork()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("叫停后构建返回 %v,期望 context.Canceled", err)
		}
	case <-time.After(hangGuardTimeout):
		t.Fatalf("叫停 %s 后构建仍停在全局写锁上", hangGuardTimeout)
	}
	usageMutationMu.Unlock()
	locked = false
	if err := db.CompareAndSwapSettings(context.Background(), 0, usage.DefaultSettings()); err != nil {
		t.Fatalf("叫停后台工作后写库失败: %v", err)
	}
}
