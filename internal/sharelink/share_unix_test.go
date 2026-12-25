//go:build !windows

package sharelink

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestLinkOpensServesThePageAndStopsClean(t *testing.T) {
	t.Setenv("TUNNEL_TOKEN", "用户别的隧道的令牌")
	t.Setenv("TMPDIR", t.TempDir())
	tool := fakeTool(t, openedOutput, staysOpen)
	manager := newTestManager(t, tool)
	if status := publish(t, manager, "2026 年度回顾"); status.State != StateStarting || status.URL != "" {
		t.Fatalf("刚开始 = %+v", status)
	}
	status := awaitStatus(t, manager, "链接打开", open)
	path, found := strings.CutPrefix(status.URL, "https://quiet-paper-lantern-seven.trycloudflare.com/")
	if !found || status.Reach != ReachOK || status.Problem != ProblemNone || time.Until(status.ExpiresAt) > quickTiming.lifetime || time.Until(status.ExpiresAt) <= 0 {
		t.Fatalf("打开后 = %+v", status)
	}
	origin := originOf(t, tool)
	if !strings.HasPrefix(origin, "http://127.0.0.1:") {
		t.Fatalf("隧道指向 %q, 只能是本机", origin)
	}
	if code, body := fetch(origin + "/" + path); code != http.StatusOK || !strings.Contains(body, "2026 年度回顾") {
		t.Fatalf("网页 = %d %q", code, body)
	}
	if code, _ := fetch(origin + "/"); code != http.StatusNotFound {
		t.Fatalf("根路径 = %d, 想要 404", code)
	}
	if environment, _ := os.ReadFile(tool + ".env"); strings.Contains(string(environment), "TUNNEL_") {
		t.Fatalf("环境变量带进了别的隧道的设置:\n%s", environment)
	}

	pid := toolPID(t, tool)
	if stopped := manager.Stop(); stopped != (Status{}) {
		t.Fatalf("停下后 = %+v", stopped)
	}
	if alive(pid) {
		t.Fatal("Stop 返回时 cloudflared 还活着")
	}
	eventually(t, "守在旁边的子 shell 也退出", func() bool { return !groupAlive(pid) })
	if code, body := fetch(origin + "/" + path); code != 0 {
		t.Fatalf("停下后还能打开: %d %q", code, body)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "vibeone-share-*.yml")); len(left) != 0 {
		t.Fatalf("临时配置没有删掉: %q", left)
	}
}

func TestPublishingAgainKeepsTheAddressAndChangesTheContent(t *testing.T) {
	t.Parallel()
	tool := fakeTool(t, openedOutput, staysOpen)
	manager := newTestManager(t, tool)
	publish(t, manager, "旧的")
	before := awaitStatus(t, manager, "链接打开", open)
	if after := publish(t, manager, "新的"); after != before {
		t.Fatalf("换内容以后 = %+v, 想要 %+v", after, before)
	}
	if _, body := fetch(originOf(t, tool) + before.URL[strings.LastIndex(before.URL, "/"):]); !strings.Contains(body, "新的") || strings.Contains(body, "旧的") {
		t.Fatalf("网页 = %q", body)
	}
}

// route 假装去外网的一条路:每 broken 个新连接里有一个打不开,1 是全打不开,0 是全打得开。tried 数来过几个。
type route struct{ broken, tried atomic.Int64 }

func (route *route) opens() bool {
	count, broken := route.tried.Add(1), route.broken.Load()
	return broken == 0 || count%broken != 0
}

// fakeOutside 假装外网:edge 是经主域名的路,direct 是用新域名的路,early 数主域名那条路还没全通就去查新域名的次数。
type fakeOutside struct {
	edge, direct                        route
	early                               atomic.Int32
	firstEdgeAt, lastEdgeAt, firstUseAt atomic.Int64 // 第一次、最后一次经主域名,第一次用新域名的时刻
}

func (outside *fakeOutside) probe(_ context.Context, _ string, throughPublicHost bool) bool {
	now := time.Now().UnixNano()
	if throughPublicHost {
		outside.firstEdgeAt.CompareAndSwap(0, now)
		outside.lastEdgeAt.Store(now)
		return outside.edge.opens()
	}
	if outside.edge.broken.Load() != 0 {
		outside.early.Add(1)
	}
	outside.firstUseAt.CompareAndSwap(0, now)
	return outside.direct.opens()
}

// enoughTries 是「一直在试」的意思:试过这么多个连接还没给出链接,就是真的不给。
const enoughTries = 200

func stillHidden(t *testing.T, manager *Manager, what string, tried *atomic.Int64) {
	t.Helper()
	from := tried.Load()
	eventually(t, what+"时一直在试", func() bool { return tried.Load() > from+enoughTries })
	if status := manager.Status(); status != (Status{State: StateStarting}) {
		t.Fatalf("%s就给出了链接: %+v", what, status)
	}
}

func TestLinkIsHandedOverOnlyAfterItReallyOpens(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
	manager.timing.quiet, manager.timing.settle = 200*time.Millisecond, 60*time.Millisecond
	outside := &fakeOutside{}
	outside.edge.broken.Store(1)
	outside.direct.broken.Store(1)
	manager.probe = outside.probe
	started := time.Now().UnixNano()
	publish(t, manager, "回顾")
	stillHidden(t, manager, "新域名还没生效", &outside.edge.tried)
	outside.edge.broken.Store(0)
	stillHidden(t, manager, "用新域名还打不开", &outside.direct.tried)
	outside.direct.broken.Store(0)
	if status := awaitStatus(t, manager, "给出链接", open); status.URL == "" || status.Reach != ReachOK {
		t.Fatalf("给出的链接 = %+v", status)
	}
	if outside.early.Load() != 0 {
		t.Fatalf("新域名生效前就去查过 %d 次", outside.early.Load())
	}
	if waited := time.Duration(outside.firstEdgeAt.Load() - started); waited < manager.timing.quiet {
		t.Fatalf("刚开始 %v 就去试, 说好等 %v", waited, manager.timing.quiet)
	}
	if waited := time.Duration(outside.firstUseAt.Load() - outside.lastEdgeAt.Load()); waited < manager.timing.settle {
		t.Fatalf("刚生效 %v 就去查新域名, 说好等 %v", waited, manager.timing.settle)
	}
}

// 新域名刚生效时,同一个链接这次能打开、下次又打不开。这时给出去,用户一点就是错误页。
func TestLinkThatOnlySometimesOpensIsNotHandedOver(t *testing.T) {
	t.Parallel()
	for name, flaky := range map[string]func(*fakeOutside) (*route, int64){
		"经主域名时好时坏": func(outside *fakeOutside) (*route, int64) { return &outside.edge, 14 },
		"用新域名时好时坏": func(outside *fakeOutside) (*route, int64) { return &outside.direct, 4 },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
			outside := &fakeOutside{}
			path, oneIn := flaky(outside)
			path.broken.Store(oneIn)
			manager.probe = outside.probe
			publish(t, manager, "回顾")
			stillHidden(t, manager, "时好时坏", &path.tried)
			path.broken.Store(0)
			if status := awaitStatus(t, manager, "稳定以后给出链接", open); status.Reach != ReachOK || outside.early.Load() != 0 {
				t.Fatalf("稳定以后 = %+v, 提前用了新域名 %d 次", status, outside.early.Load())
			}
		})
	}
}

// 已经有一个打不开了,其余几个连接不能拖着整轮等到各自超时。
func TestRoundStopsAtTheFirstFailure(t *testing.T) {
	t.Parallel()
	manager := NewManager(context.Background(), t.Logf)
	var failed atomic.Bool
	manager.probe = func(ctx context.Context, _ string, _ bool) bool {
		if failed.CompareAndSwap(false, true) {
			return false
		}
		<-ctx.Done()
		return false
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if manager.opens(context.Background(), newAddress, true) {
			t.Error("有一个打不开,这一轮不能算通")
		}
	}()
	awaitClosed(t, "一轮试完", finished)
}

func TestLinkThatNeverOpensFromHereSaysSo(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
	manager.timing.edgeFor, manager.timing.recheckFor = 5*time.Millisecond, 5*time.Millisecond
	manager.probe = func(context.Context, string, bool) bool { return false }
	publish(t, manager, "回顾")
	if status := awaitStatus(t, manager, "试完一轮", func(status Status) bool { return status.Reach == ReachFailed }); status.URL == "" || status.State != StateOpen {
		t.Fatalf("打不开时也要给出链接,对方可能打得开: %+v", status)
	}
}

func TestFailuresSayWhy(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		tool   string
		adjust func(*Manager)
		want   Problem
	}{
		"没装":     {adjust: func(manager *Manager) { manager.find = func() (string, error) { return "", errMissing } }, want: ProblemMissing},
		"被限流":    {tool: fakeTool(t, limitedOutput, "exit 1"), want: ProblemLimited},
		"连不上网":   {tool: fakeTool(t, offlineOutput, "exit 1"), want: ProblemUnreachable},
		"一直连不上":  {tool: fakeTool(t, "还在连", staysOpen), adjust: func(manager *Manager) { manager.timing.connect = 20 * time.Millisecond }, want: ProblemUnreachable},
		"开着开着断了": {tool: fakeTool(t, openedOutput, "sleep 0.1; exit 1"), want: ProblemBroken},
		"到时间自动停": {tool: fakeTool(t, openedOutput, staysOpen), adjust: func(manager *Manager) { manager.timing.lifetime = 100 * time.Millisecond }, want: ProblemExpired},
		"文件不能执行": {tool: filepath.Join(t.TempDir(), "没有这个文件"), want: ProblemUnreachable},
	}
	for name, item := range cases {
		t.Run(name, func(t *testing.T) {
			manager := newTestManager(t, item.tool)
			if item.adjust != nil {
				item.adjust(manager)
			}
			publish(t, manager, "回顾")
			status := awaitStatus(t, manager, "停下", func(status Status) bool { return status.State == StateNone })
			if status != (Status{Problem: item.want}) {
				t.Fatalf("状态 = %+v, 想要原因 %q", status, item.want)
			}
			if _, err := os.Stat(item.tool + ".args"); err == nil {
				eventually(t, "本机的端口关掉", func() bool { code, _ := fetch(originOf(t, item.tool) + "/"); return code == 0 })
			}
			if again := publish(t, manager, "再来"); again.State != StateStarting {
				t.Fatalf("失败以后不能再开: %+v", again)
			}
		})
	}
}

// cloudflared 报错时会写出访问的完整网址;拿到它就能看内容,不能进日志。
func TestLogsNeverContainTheLink(t *testing.T) {
	t.Parallel()
	tool := fakeTool(t, openedOutput, `read -r path < "$0.path"; echo "ERR Request failed dest=https://quiet-paper-lantern-seven.trycloudflare.com$path event=0" >&2; exit 1`)
	if err := syscall.Mkfifo(tool+".path", 0o600); err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, tool)
	var mu sync.Mutex
	var logged []string
	manager.logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, fmt.Sprintf(format, args...))
	}
	publish(t, manager, "回顾")
	status := awaitStatus(t, manager, "链接打开", open)
	secret := status.URL[strings.LastIndex(status.URL, "/")+1:]
	if err := os.WriteFile(tool+".path", []byte("/"+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "写日志", func() bool { mu.Lock(); defer mu.Unlock(); return len(logged) > 0 })
	mu.Lock()
	defer mu.Unlock()
	if text := strings.Join(logged, "\n"); strings.Contains(text, secret) || strings.Contains(text, "quiet-paper") || !strings.Contains(text, "Request failed") {
		t.Fatalf("日志 = %q", text)
	}
}
