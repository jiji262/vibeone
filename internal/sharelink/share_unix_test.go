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

// fakeOutside 假装外网:edge 是新域名生效没有,direct 是用新域名能不能打开,early 数生效之前就去查新域名的次数。
type fakeOutside struct {
	edge, direct       atomic.Bool
	early              atomic.Int32
	liveAt, firstUseAt atomic.Int64 // 看到生效、第一次用新域名的时刻
}

func (outside *fakeOutside) probe(_ context.Context, _ string, throughPublicHost bool) bool {
	now := time.Now().UnixNano()
	if throughPublicHost {
		live := outside.edge.Load()
		if live {
			outside.liveAt.CompareAndSwap(0, now)
		}
		return live
	}
	if !outside.edge.Load() {
		outside.early.Add(1)
	}
	outside.firstUseAt.CompareAndSwap(0, now)
	return outside.direct.Load()
}

func TestSlowLinkIsHandedOverUnconfirmedAndConfirmedLater(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
	manager.timing.patience = 5 * time.Millisecond
	outside := &fakeOutside{}
	manager.probe = outside.probe
	publish(t, manager, "回顾")
	status := awaitStatus(t, manager, "等够了先给出链接", open)
	if status.URL == "" || status.Reach != ReachChecking {
		t.Fatalf("没生效时 = %+v", status)
	}
	outside.direct.Store(true)
	outside.edge.Store(true)
	after := awaitStatus(t, manager, "生效后确认能打开", func(status Status) bool { return status.Reach == ReachOK })
	if after.URL != status.URL || after.ExpiresAt != status.ExpiresAt || outside.early.Load() != 0 {
		t.Fatalf("确认后 = %+v, 原来 = %+v, 生效前查了新域名 %d 次", after, status, outside.early.Load())
	}
}

func TestLinkIsHandedOverOnlyAfterItOpensFromOutside(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
	manager.timing.settle = 60 * time.Millisecond
	outside := &fakeOutside{}
	manager.probe = outside.probe
	publish(t, manager, "回顾")
	eventually(t, "连上", func() bool { return manager.Status().State == StateStarting })
	time.Sleep(20 * time.Millisecond)
	if status := manager.Status(); status.State != StateStarting || status.URL != "" {
		t.Fatalf("还打不开就给出了链接: %+v", status)
	}
	outside.edge.Store(true)
	status := awaitStatus(t, manager, "给出链接", open)
	if status.Reach != ReachChecking {
		t.Fatalf("新域名还打不开时 = %+v", status)
	}
	outside.direct.Store(true)
	awaitStatus(t, manager, "确认能打开", func(status Status) bool { return status.Reach == ReachOK })
	if outside.early.Load() != 0 {
		t.Fatalf("新域名生效前就去查过 %d 次", outside.early.Load())
	}
	if waited := time.Duration(outside.firstUseAt.Load() - outside.liveAt.Load()); waited < manager.timing.settle {
		t.Fatalf("刚生效 %v 就去查新域名, 说好等 %v", waited, manager.timing.settle)
	}
}

func TestLinkThatNeverOpensFromHereSaysSo(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, fakeTool(t, openedOutput, staysOpen))
	manager.timing.patience, manager.timing.edgeFor, manager.timing.recheckFor = 5*time.Millisecond, 5*time.Millisecond, 5*time.Millisecond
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
