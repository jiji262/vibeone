// Package sharelink 把一张图用 Cloudflare 的临时隧道放到网上,给别人看一会儿。
//
// 本机只开一个随机端口的网站,里面除了这张图什么都没有;cloudflared 把它接到外网。
// 应用怎么没的隧道都会跟着关:正常停止走 Stop,崩溃和强制退出由 startGuarded 兜底。
package sharelink

import (
	"context"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	headerTimeout = 10 * time.Second
	longestLogged = 300

	// 新域名刚生效的几十秒里,同一个链接这次能打开、下次又是 530。
	// 所以一轮同时开这么多个新连接,连着这么多轮全都打开,才算真的能打开。
	connectionsPerRound = 6
	steadyRounds        = 3
)

type timing struct {
	connect      time.Duration // 多久没连上就算连不上
	quiet        time.Duration // 连上之后先等多久,才第一次去试
	edgeEvery    time.Duration // 经主域名多久试一轮
	edgeFor      time.Duration // 一共试多久
	settle       time.Duration // 经主域名稳定能打开之后,再等多久才第一次用新域名
	recheckEvery time.Duration // 第一次用新域名没打开时,多久再试一轮
	recheckFor   time.Duration
	lifetime     time.Duration // 忘了停也只开这么久
	clockEvery   time.Duration // 多久看一次钟,到没到时间
}

// 按 2026-12-25 在一个网络上开了十来条的实测定的:新域名在连上之后 0～28 秒才有(Cloudflare 自己的测试按两分钟等);
// 还没有就去试,接下来半分多钟都打不开;有了以后,别的地方可能还要再晚几秒,而对方那边通没通,这台电脑看不到。
// 所以先等 quiet 再试,多半一次就通,从开始到给出链接四十多秒,界面上说的是「一般不到一分钟」。
// recheckFor 要比「不存在」被 DNS 缓存的一分钟长。
var defaultTiming = timing{
	connect: 40 * time.Second, quiet: 30 * time.Second, edgeEvery: time.Second, edgeFor: 100 * time.Second,
	settle: 2 * time.Second, recheckEvery: 10 * time.Second, recheckFor: 90 * time.Second,
	lifetime: 24 * time.Hour, clockEvery: 30 * time.Second,
}

// Manager 同一时间最多给出一条链接。
type Manager struct {
	parent context.Context
	logf   func(string, ...any)
	timing timing
	now    func() time.Time
	find   func() (string, error)
	open   func(ctx context.Context, path, origin string) (*tunnel, error)
	probe  func(ctx context.Context, address string, throughPublicHost bool) bool

	mu      sync.Mutex
	current *share
	status  Status
	live    map[*share]struct{} // 还没收拾干净的,包括已经停下、正在关隧道的
}

type share struct {
	site    *site
	origin  string
	server  *http.Server
	expires time.Time
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewManager 只做准备,Publish 之前不开端口、不起进程。parent 结束时链接跟着关。
func NewManager(parent context.Context, logf func(string, ...any)) *Manager {
	return &Manager{
		parent: parent, logf: logf, timing: defaultTiming, now: time.Now, find: locate, open: openTunnel, probe: probe,
		live: make(map[*share]struct{}),
	}
}

// Publish 把 page 放到链接里。已经有链接时换掉内容、地址不变;没有就开一条。立刻返回,进展看 Status。
func (manager *Manager) Publish(page Page) (Status, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.current != nil {
		manager.current.site.page.Store(&page)
		return manager.status, nil
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Status{}, err
	}
	ctx, cancel := context.WithCancel(manager.parent)
	site := newSite(page)
	opened := &share{
		site: site, origin: "http://" + listener.Addr().String(), cancel: cancel, done: make(chan struct{}),
		server:  &http.Server{Handler: site, ReadHeaderTimeout: headerTimeout, ErrorLog: log.New(io.Discard, "", 0)},
		expires: manager.now().Round(0).Add(manager.timing.lifetime), // Round(0) 去掉单调时钟,只按钟点算
	}
	manager.current, manager.status = opened, Status{State: StateStarting}
	manager.live[opened] = struct{}{}
	go func() { _ = opened.server.Serve(listener) }()
	go manager.run(ctx, opened)
	return manager.status, nil
}

func (manager *Manager) Status() Status {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	return manager.status
}

// Stop 停掉链接,等内容和隧道都关掉才返回;正在自己收尾的也一起等。没有链接时什么都不做。
func (manager *Manager) Stop() Status {
	manager.mu.Lock()
	manager.current, manager.status = nil, Status{}
	ending := slices.Collect(maps.Keys(manager.live))
	manager.mu.Unlock()
	for _, each := range ending {
		each.cancel()
	}
	for _, each := range ending {
		<-each.done
	}
	return manager.Status()
}

func (manager *Manager) run(ctx context.Context, opened *share) {
	defer close(opened.done)
	defer opened.cancel()
	ctx, cancel := manager.untilExpiry(ctx, opened.expires)
	defer cancel()
	tunnel, err := manager.serve(ctx, opened)
	// 先改状态再收拾:收拾要等隧道退出,这期间再点「生成链接」应该开一条新的,而不是换到这条正在关的里面。
	manager.detach(opened, problemOf(err))
	opened.site.page.Store(nil)
	if tunnel != nil {
		tunnel.close()
		manager.logEnd(err, tunnel, opened)
	}
	// 隧道没了才放开端口:早一步,别的程序接着用上这个端口,就会被它带到外网。
	_ = opened.server.Close()
	manager.mu.Lock()
	delete(manager.live, opened)
	manager.mu.Unlock()
}

// untilExpiry 到了 deadline 这个钟点就结束。不用 context 自带的期限:电脑睡眠时它不走,
// 而界面上写的是钟点,合上盖子过一夜,链接就会超过说好的时间还开着。
func (manager *Manager) untilExpiry(parent context.Context, deadline time.Time) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	go func() {
		ticker := time.NewTicker(manager.timing.clockEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !manager.now().Before(deadline) {
					cancel(errExpired)
				}
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// serve 开隧道、确认能打开,然后一直等到该停的时候,返回要收拾的隧道和停下的原因。
func (manager *Manager) serve(ctx context.Context, opened *share) (*tunnel, error) {
	path, err := manager.find()
	if err != nil {
		return nil, err
	}
	tunnel, err := manager.open(ctx, path, opened.origin)
	if err != nil {
		manager.logf("临时链接没开成: %v", err)
		return nil, errUnreachable
	}
	address, err := tunnel.awaitConnected(ctx, manager.timing.connect)
	if err != nil {
		return tunnel, err
	}
	alive, end := context.WithCancel(ctx)
	defer end()
	go func() { <-tunnel.exited; end() }()
	manager.confirm(alive, opened, address+opened.site.path)
	<-alive.Done()
	if ctx.Err() != nil {
		return tunnel, context.Cause(ctx)
	}
	return tunnel, errBroken
}

// logEnd 记下 cloudflared 的最后一句话,界面只显示归类后的原因。用户自己停的不记。
// 它报错时会带上访问的完整网址,域名和路径都要遮掉。
func (manager *Manager) logEnd(err error, tunnel *tunnel, opened *share) {
	if problemOf(err) == ProblemNone {
		return
	}
	seen := tunnel.output()
	line := strings.ReplaceAll(seen.lastLine, opened.site.path, "/<路径>")
	if seen.address != "" {
		line = strings.ReplaceAll(line, strings.TrimPrefix(seen.address, "https://"), "<地址>")
	}
	if len(line) > longestLogged {
		line = line[:longestLogged]
	}
	manager.logf("临时链接停了: %v, cloudflared 最后一句 %q", err, line)
}

// confirm 等链接稳定能打开了才把地址交给界面:早交一步,用户一点就是错误页。
// 一直打不开最后也会给,对方的网络不一定一样,界面上会写明从这台电脑打不开。
func (manager *Manager) confirm(ctx context.Context, opened *share, address string) {
	limits := manager.timing
	through := func(ctx context.Context) bool { return manager.opens(ctx, address, true) }
	direct := func(ctx context.Context) bool { return manager.opens(ctx, address, false) }

	pause(ctx, limits.quiet)
	if retry(ctx, limits.edgeEvery, limits.edgeFor, inARow(steadyRounds, through)) {
		pause(ctx, limits.settle)
	}
	reach := ReachFailed
	if direct(ctx) || retry(ctx, limits.recheckEvery, limits.recheckFor, direct) {
		reach = ReachOK
	}
	manager.update(ctx, opened, Status{State: StateOpen, URL: address, Reach: reach, ExpiresAt: opened.expires})
}

// opens 试一轮:同时开几个新连接,全都打开了才算。有一个打不开就叫停其余的,等它们都收了才返回。
func (manager *Manager) opens(ctx context.Context, address string, throughPublicHost bool) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan bool)
	for range connectionsPerRound {
		go func() { results <- manager.probe(ctx, address, throughPublicHost) }()
	}
	all := true
	for range connectionsPerRound {
		if !<-results {
			all = false
			cancel()
		}
	}
	return all
}

// update 只写还开着的那条链接:已经停下、或者隧道已经断了,晚到的结果不算数。
func (manager *Manager) update(ctx context.Context, opened *share, status Status) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.current == opened && ctx.Err() == nil {
		manager.status = status
	}
}

// detach 让 opened 不再是当前的链接。用户已经停掉它、又开了新的时,不动新的。
func (manager *Manager) detach(opened *share, problem Problem) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.current == opened {
		manager.current, manager.status = nil, Status{Problem: problem}
	}
}
