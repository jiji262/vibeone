package backend

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// signalTimeout 只是失败兜底:正确实现下每个信号都会立刻到达,超时即判红,不参与同步。
const signalTimeout = 5 * time.Second

// history 维护写的是 history 目录,原先在 forwarder.NewService 里 fire-and-forget 启动:
// Stop 与退出流程不等它,测试的 TempDir 清理与它赛跑(C17A 诊断测试偶发 directory not empty)。
// Stop 必须取消并等到每一轮在途维护退出,包括 rebuild 换掉 forwarder 服务时留下的旧一轮。
func TestStopWaitsForEveryInFlightHistoryMaintenance(t *testing.T) {
	host := newListenTestHost(t, freeAddr(t))
	entered := make(chan string, 2)
	cancelled := make(chan struct{}, 2)
	releases := []chan struct{}{make(chan struct{}), make(chan struct{})}
	var runs atomic.Int32
	host.maintenance.run = func(ctx context.Context, historyRoot string) error {
		release := releases[runs.Add(1)-1]
		entered <- historyRoot
		<-ctx.Done()
		cancelled <- struct{}{}
		<-release // 取消之后仍有一段收尾写入
		return ctx.Err()
	}
	// 两次 rebuild:第二次换掉 forwarder 服务时,第一轮维护不能就此无人等待。
	for range 2 {
		if err := host.rebuild(host.configs.Current()); err != nil {
			t.Fatalf("rebuild() error = %v", err)
		}
		if root := awaitSignal(t, entered, "rebuild 之后维护未在后台启动"); root != appdata.HistoryRootPath() {
			t.Fatalf("维护根目录 = %q, want %q", root, appdata.HistoryRootPath())
		}
	}

	dones := maintenanceDones(host)
	current := dones[len(dones)-1]

	stopped := make(chan error, 1)
	go func() { stopped <- host.Stop(context.Background()) }()
	for range 2 {
		awaitSignal(t, cancelled, "Stop 未取消在途维护")
	}
	// 先放行当前这一轮并等它彻底退出:Stop 仍须等被换掉的那一轮。
	close(releases[1])
	awaitSignal(t, current, "放行后当前这一轮维护未退出")
	waitUntilStopBlocks(t, stopped)
	close(releases[0])
	if err := awaitSignal(t, stopped, "放行全部维护后 Stop 仍未返回"); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

// 维护卡在不感知 ctx 的文件操作上时,Stop 仍必须按 ctx 返回,不能卡住 StopProxy / 退出流程。
func TestStopReturnsWithinContextWhenHistoryMaintenanceIgnoresCancel(t *testing.T) {
	host := newListenTestHost(t, freeAddr(t))
	entered := make(chan string, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	host.maintenance.run = func(_ context.Context, historyRoot string) error {
		entered <- historyRoot
		<-release
		return nil
	}
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("rebuild() error = %v", err)
	}
	awaitSignal(t, entered, "rebuild 之后维护未在后台启动")

	stopWithin(t, host, 100*time.Millisecond)
}

// maintenanceDones 按启动顺序取出 Host 记着的每一轮维护的 done。
func maintenanceDones(host *Host) []<-chan struct{} {
	host.maintenance.mu.Lock()
	defer host.maintenance.mu.Unlock()
	dones := make([]<-chan struct{}, 0, len(host.maintenance.runs))
	for _, run := range host.maintenance.runs {
		dones = append(dones, run.done)
	}
	return dones
}

func awaitSignal[T any](t *testing.T, signal <-chan T, failure string) T {
	t.Helper()
	select {
	case value := <-signal:
		return value
	case <-time.After(signalTimeout):
		t.Fatal(failure)
	}
	var zero T
	return zero
}

// waitUntilStopBlocks 不靠 sleep 判定 Stop 正在等待:轮询全部 goroutine 栈,直到 Stop 所在的
// goroutine 停在 channel 等待上。Stop 先一步返回,说明它没等在途维护,当场判红。
func waitUntilStopBlocks(t *testing.T, stopped <-chan error) {
	t.Helper()
	deadline := time.Now().Add(signalTimeout)
	buf := make([]byte, 1<<20)
	for {
		select {
		case err := <-stopped:
			t.Fatalf("在途维护还没退出 Stop 就返回了 (err=%v)", err)
		default:
		}
		if stopBlockedOnChannel(string(buf[:runtime.Stack(buf, true)])) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("Stop 既没返回也没停在等待上")
		}
		runtime.Gosched()
	}
}

func stopBlockedOnChannel(stacks string) bool {
	for _, block := range strings.Split(stacks, "\n\n") {
		header, _, _ := strings.Cut(block, "\n")
		waiting := strings.Contains(header, "[select") || strings.Contains(header, "[chan receive")
		if waiting && strings.Contains(block, ".(*Host).Stop(") {
			return true
		}
	}
	return false
}
