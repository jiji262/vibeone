package backend

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/backend/forwarder"
)

// transcript 回填是 O(全部历史) 的工作:Start 不能等它,Stop 要取消它并等它退出,
// 否则退出时会在 agent-transcripts 里留下半截临时文件。被取消的回填下次 Start 重跑。
func TestStartRunsTranscriptBackfillInBackgroundAndStopCancelsIt(t *testing.T) {
	host := newBackfillTestHost(t)
	started := make(chan string, 2)
	exited := make(chan struct{}, 2)
	host.backfill.run = func(ctx context.Context, historyRoot string) (forwarder.TranscriptBackfillReport, error) {
		defer func() { exited <- struct{}{} }()
		started <- historyRoot
		<-ctx.Done()
		// 模拟收尾当前会话:Stop 若不等待,就会在这段时间内先返回。
		time.Sleep(100 * time.Millisecond)
		return forwarder.TranscriptBackfillReport{}, ctx.Err()
	}

	startAndAwaitBackfill(t, host, started)
	stopHost(t, host)
	select {
	case <-exited:
	default:
		t.Fatal("Stop 返回时回填仍在运行")
	}

	startAndAwaitBackfill(t, host, started)
	stopHost(t, host)
}

// 跑完一次就不再重跑:StopProxy → StartProxy 不应再次扫描全部历史。
func TestCompletedTranscriptBackfillRunsOncePerHost(t *testing.T) {
	host := newBackfillTestHost(t)
	var calls atomic.Int32
	host.backfill.run = func(context.Context, string) (forwarder.TranscriptBackfillReport, error) {
		calls.Add(1)
		return forwarder.TranscriptBackfillReport{}, nil
	}

	for range 2 {
		startHost(t, host)
		stopHost(t, host)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("完成过的回填不应重跑, calls = %d", got)
	}
}

// 回填卡在不感知 ctx 的会话锁等待里(最长 30s)时,Stop 仍必须按 ctx 返回,
// 否则持 lifecycleMu 的 StopProxy / 退出流程会被一起卡住。
func TestStopReturnsWithinContextWhenBackfillIgnoresCancel(t *testing.T) {
	host := newBackfillTestHost(t)
	started := make(chan string, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	host.backfill.run = func(_ context.Context, historyRoot string) (forwarder.TranscriptBackfillReport, error) {
		started <- historyRoot
		<-release
		return forwarder.TranscriptBackfillReport{}, context.Canceled
	}
	startAndAwaitBackfill(t, host, started)

	stopWithin(t, host, 100*time.Millisecond)
	if host.IsRunning() {
		t.Fatal("Stop 之后后端不应仍在运行")
	}
}

// Stop 等回填超时后立刻 Start:旧的一轮还在退出,新的 Start 不能就此放弃,
// 旧一轮以取消告终后要补跑一轮,否则整个会话都没有回填。
func TestStartAfterTimedOutStopRerunsBackfill(t *testing.T) {
	host := newBackfillTestHost(t)
	started := make(chan string, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	host.backfill.run = func(_ context.Context, historyRoot string) (forwarder.TranscriptBackfillReport, error) {
		started <- historyRoot
		if calls.Add(1) == 1 {
			<-release
			return forwarder.TranscriptBackfillReport{}, context.Canceled
		}
		return forwarder.TranscriptBackfillReport{}, nil
	}
	startAndAwaitBackfill(t, host, started)
	stopWithin(t, host, 50*time.Millisecond)

	startHost(t, host)
	close(release)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("旧一轮退出后应补跑回填, calls = %d", calls.Load())
	}
}

// 反向不变量:Start 之后又 Stop 了,旧一轮退出时就不能再补跑——后端已经停了。
func TestStopAfterRestartCancelsPendingRerun(t *testing.T) {
	host := newBackfillTestHost(t)
	started := make(chan string, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	host.backfill.run = func(_ context.Context, historyRoot string) (forwarder.TranscriptBackfillReport, error) {
		started <- historyRoot
		calls.Add(1)
		<-release
		return forwarder.TranscriptBackfillReport{}, context.Canceled
	}
	startAndAwaitBackfill(t, host, started)
	stopWithin(t, host, 50*time.Millisecond)
	startHost(t, host)
	stopWithin(t, host, 50*time.Millisecond)
	close(release)

	deadline := time.Now().Add(3 * time.Second)
	for backfillInFlight(host) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if backfillInFlight(host) || calls.Load() != 1 {
		t.Fatalf("Stop 之后不应补跑, calls = %d", calls.Load())
	}
}

// stopWithin 以 timeout 为 Stop 的 ctx,并最多再等 1s:Stop 一旦不再有界,
// 测试当场失败,而不是挂到包级超时、连带整个包的结果作废。可在 t.Cleanup 中使用。
func stopWithin(t *testing.T, host *Host, timeout time.Duration) {
	t.Helper()
	const grace = time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	stopped := make(chan struct{})
	go func() {
		defer cancel()
		_ = host.Stop(ctx)
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(timeout + grace):
		t.Errorf("Stop 未在 %s 内返回", timeout+grace)
	}
}

func backfillInFlight(host *Host) bool {
	host.backfill.mu.Lock()
	defer host.backfill.mu.Unlock()
	return host.backfill.done != nil
}

// Shutdown 常把 ctx 用到截止:回填若早已退出,await 不能因 select 随机选边把它误报成超时。
func TestAwaitPrefersFinishedBackfillOverExpiredContext(t *testing.T) {
	var backfill transcriptBackfill
	done := make(chan struct{})
	close(done)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 1000 {
		if err := backfill.await(ctx, done); err != nil {
			t.Fatalf("回填已退出却报告超时: %v", err)
		}
	}
}

// newBackfillTestHost 建一个监听空闲端口的 host,测试结束(含 t.Fatal)时一定 Stop。
func newBackfillTestHost(t *testing.T) *Host {
	t.Helper()
	host := newListenTestHost(t, freeAddr(t))
	t.Cleanup(func() { stopWithin(t, host, 3*time.Second) })
	return host
}

// startHost 有界地等 Start 返回:回填若被改回同步执行,这里立刻失败,而不是拖到包级超时。
func startHost(t *testing.T, host *Host) {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- host.Start(context.Background()) }()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Start 被回填阻塞")
	}
}

func startAndAwaitBackfill(t *testing.T, host *Host, started <-chan string) {
	t.Helper()
	startHost(t, host)
	select {
	case root := <-started:
		if root != appdata.HistoryRootPath() {
			t.Fatalf("回填根目录 = %q, want %q", root, appdata.HistoryRootPath())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Start 之后回填未在后台启动")
	}
}

// freeAddr 取一个当前空闲的本机端口:配置校验不接受端口 0。
func freeAddr(t *testing.T) string {
	t.Helper()
	addr, listener := occupiedAddr(t)
	_ = listener.Close()
	return addr
}

func stopHost(t *testing.T, host *Host) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := host.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}
