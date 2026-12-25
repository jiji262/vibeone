//go:build !windows

package sharelink

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// heldTunnel 让 manager 开出来的隧道在 release 之前一直关不掉,收尾停在哪一步由测试说了算。
func heldTunnel(manager *Manager) (release func()) {
	connected, exited := make(chan struct{}), make(chan struct{})
	close(connected)
	manager.open = func(context.Context, string, string) (*tunnel, error) {
		held := &tunnel{connected: connected, exited: exited, stop: func() {}}
		held.seen.address = "https://quiet-paper-lantern-seven.trycloudflare.com"
		return held, nil
	}
	return sync.OnceFunc(func() { close(exited) })
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// 停止的顺序:内容立刻收走,端口占着不放,直到隧道真的没了;谁调的 Stop 都要等到那时。
func TestStopTakesTheContentAwayFirstAndFreesThePortLast(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, "不会真的启动")
	release := heldTunnel(manager)
	t.Cleanup(release)
	publish(t, manager, "回顾")
	manager.mu.Lock()
	origin := manager.current.origin
	manager.mu.Unlock()
	status := awaitStatus(t, manager, "链接打开", open)
	page := origin + status.URL[strings.LastIndex(status.URL, "/"):]
	if code, _ := fetch(page); code != http.StatusOK {
		t.Fatalf("开着的时候 = %d", code)
	}
	stopped := stopInBackground(manager)
	eventually(t, "内容收走", func() bool { code, _ := fetch(page); return code == http.StatusNotFound })
	if listener, err := net.Listen("tcp", strings.TrimPrefix(origin, "http://")); err == nil {
		_ = listener.Close()
		t.Fatal("隧道还开着就放开了端口,别的程序会被带到外网")
	}
	// 点了停止马上退出应用:后来的 Stop 也要等隧道关掉。
	again := stopInBackground(manager)
	time.Sleep(20 * time.Millisecond)
	if closed(stopped) || closed(again) {
		t.Fatal("隧道还没关掉,Stop 就返回了")
	}
	release()
	awaitClosed(t, "Stop", stopped)
	awaitClosed(t, "第二次 Stop", again)
	if code, _ := fetch(page); code != 0 {
		t.Fatalf("停下后端口还开着: %d", code)
	}
}

// 请它退出它不理时,等一会儿就强制结束,不会一直陪着。
func TestStopForcesAStubbornTunnel(t *testing.T) {
	t.Parallel()
	tool := fakeTool(t, openedOutput, stubborn)
	manager := newTestManager(t, tool)
	publish(t, manager, "回顾")
	awaitStatus(t, manager, "链接打开", open)
	pid := toolPID(t, tool)
	awaitClosed(t, "Stop", stopInBackground(manager))
	if alive(pid) {
		t.Fatal("Stop 返回时 cloudflared 还活着")
	}
	eventually(t, "整组结束", func() bool { return !groupAlive(pid) })
}

// 装的要是一个启动脚本,真正的 cloudflared 是它的子进程:停止要连子进程一起带走,脚本先退出也要看得出来。
func TestWrappedToolIsStoppedAndNoticedLikeADirectOne(t *testing.T) {
	t.Parallel()
	tool := fakeTool(t, openedOutput, wrapped)
	manager := newTestManager(t, tool)
	publish(t, manager, "回顾")
	awaitStatus(t, manager, "链接打开", open)
	pid := toolPID(t, tool)
	awaitClosed(t, "Stop", stopInBackground(manager))
	eventually(t, "子进程也结束", func() bool { return !groupAlive(pid) })

	leaving := fakeTool(t, openedOutput, "sleep 600 &\nsleep 0.1\nexit 1")
	manager.find = func() (string, error) { return leaving, nil }
	publish(t, manager, "回顾")
	awaitStatus(t, manager, "看出断了", func(status Status) bool { return status == Status{Problem: ProblemBroken} })
	pid = toolPID(t, leaving)
	eventually(t, "留下的子进程也收掉", func() bool { return !groupAlive(pid) })
}

// 旧链接还在收尾时又点了「生成链接」:开的是新的,旧的收完尾也不影响它。
func TestPublishingWhileTheOldLinkIsStillClosingOpensANewOne(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, stubborn))
	var clock atomic.Int64
	manager.now = func() time.Time { return time.Now().Add(time.Duration(clock.Load())) }
	publish(t, manager, "旧的")
	first := awaitStatus(t, manager, "链接打开", open)
	var closing *share
	manager.mu.Lock()
	closing = manager.current
	manager.mu.Unlock()

	clock.Store(int64(quickTiming.lifetime)) // 到时间了,旧的开始收尾,它不肯退,要等两秒
	awaitStatus(t, manager, "一开始收尾就不再说开着", func(status Status) bool { return status == Status{Problem: ProblemExpired} })
	clock.Store(0)
	tool := fakeTool(t, openedOutput, staysOpen)
	manager.find = func() (string, error) { return tool, nil }
	publish(t, manager, "新的")
	second := awaitStatus(t, manager, "新链接打开", open)
	if _, body := fetch(pageOn(t, tool, second)); second.URL == first.URL || !strings.Contains(body, "新的") {
		t.Fatalf("新链接 = %+v, 内容 = %q", second, body)
	}
	awaitClosed(t, "旧的收完尾", closing.done)
	if status := manager.Status(); status != second {
		t.Fatalf("旧的收完尾以后, 新链接变成了 %+v", status)
	}
}

// 电脑睡眠时单调时钟不走,醒来只有钟点是对的。
func TestLinkExpiresByTheClockEvenAfterSleep(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
	manager.timing.lifetime = 24 * time.Hour
	var slept atomic.Int64
	manager.now = func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }
	publish(t, manager, "回顾")
	status := awaitStatus(t, manager, "链接打开", open)
	if left := time.Until(status.ExpiresAt); left > 24*time.Hour || left < 23*time.Hour {
		t.Fatalf("说好的到期时间 = %v", status.ExpiresAt)
	}
	slept.Store(int64(23 * time.Hour))
	time.Sleep(20 * time.Millisecond)
	if !open(manager.Status()) {
		t.Fatal("还没到时间就停了")
	}
	slept.Store(int64(25 * time.Hour))
	awaitStatus(t, manager, "醒来就停", func(status Status) bool { return status == Status{Problem: ProblemExpired} })
}

// 停掉旧的以后它还卡在一次检查里,这时已经开了新的:旧的迟到的收尾不能动新的。
func TestLateFinishOfAStoppedLinkLeavesTheNewOneAlone(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
	release := make(chan struct{})
	var old atomic.Value
	manager.probe = func(_ context.Context, address string, _ bool) bool {
		old.CompareAndSwap(nil, address)
		if address == old.Load() {
			<-release
		}
		return true
	}
	publish(t, manager, "旧的")
	eventually(t, "旧的开始检查", func() bool { return old.Load() != nil })
	stopped := stopInBackground(manager)
	awaitStatus(t, manager, "停下", func(status Status) bool { return status == Status{} })
	publish(t, manager, "新的")
	second := awaitStatus(t, manager, "新链接打开", open)
	close(release)
	awaitClosed(t, "旧的收完尾", stopped)
	if status := manager.Status(); status != second {
		t.Fatalf("旧的收完尾以后, 新链接变成了 %+v", status)
	}
}

func TestStoppingWhileStartingCancelsIt(t *testing.T) {
	t.Parallel()
	tool := fakeTool(t, "还在连", staysOpen)
	manager := newTestManager(t, tool)
	publish(t, manager, "回顾")
	pid := toolPID(t, tool)
	if status := manager.Stop(); status != (Status{}) || alive(pid) {
		t.Fatalf("取消后 = %+v, 进程还在 = %v", status, alive(pid))
	}
}

func TestQuittingTheAppClosesTheLink(t *testing.T) {
	t.Parallel()
	tool := fakeTool(t, openedOutput, staysOpen)
	parent, quit := context.WithCancel(context.Background())
	manager := newTestManager(t, tool)
	manager.parent = parent
	publish(t, manager, "回顾")
	awaitStatus(t, manager, "链接打开", open)
	pid := toolPID(t, tool)
	quit()
	eventually(t, "隧道跟着关", func() bool { return !groupAlive(pid) })
}

// 应用被强制结束时来不及收拾:隧道留着,就成了一条指向本机端口、谁也管不到的外网入口。
func TestKillingTheAppTakesTheTunnelDown(t *testing.T) {
	t.Parallel()
	tool := fakeTool(t, openedOutput, stubborn)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	app := exec.Command(executable)
	// 被强制结束时来不及删临时配置,别留在系统的临时目录里。
	app.Env = append(os.Environ(), helperEnv+"="+tool, "TMPDIR="+t.TempDir())
	output, err := app.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "started\n" {
		t.Fatalf("扮应用的进程没起来: %q %v", line, err)
	}
	pid := toolPID(t, tool)
	if !alive(pid) {
		t.Fatal("假 cloudflared 没在跑")
	}
	if err := app.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = app.Wait()
	eventually(t, "隧道跟着结束", func() bool { return !groupAlive(pid) })
}
