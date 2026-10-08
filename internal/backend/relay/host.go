// Package relay 提供 CLI 客户端(Claude Code / Codex)的本地中继入口。
// 与 18080(MITM 代理语义)/ 18090(Cursor 私有协议)隔离,独立监听,
// 客户端配置文件里写死的 URL 指向这里,切 Provider 只动内存映射。
package relay

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
	"cursor/internal/netproxy"
	"cursor/internal/reqdiag"
)

const healthPath = "/healthz"

type Host struct {
	configs       *serverconfig.Manager
	upstream      *http.Client
	mux           http.Handler
	usageObserver atomic.Pointer[UsageObserver]
	// diag 收每请求诊断摘要;生产为 reqdiag.Default(),测试注入同步捕获。
	diag summaryRecorder

	runMu      sync.RWMutex
	httpServer *http.Server
	listenAddr string
	lastRunErr error

	// activityMu/lastRequestUnix 记录每客户端最近一次请求时间(Unix 秒),
	// 供「客户端接入」界面展示中继活跃度;与 runMu 分锁,避免请求路径争用启停锁。
	activityMu      sync.RWMutex
	lastRequestUnix map[string]int64

	// startAddrOverride 仅供测试注入 127.0.0.1:0,绕过配置层端口校验。
	startAddrOverride string

	// idleTimeoutOverride 仅供测试注入亚秒级空闲超时,生产恒为 0。
	idleTimeoutOverride time.Duration

	// streamFailureFramesOverride 仅供测试打开补终止错误帧,生产恒为 false
	// (开关以 streamFailureFramesEnabled 为准)。
	streamFailureFramesOverride bool

	// guardLog 让入口防护的每种请求头组合进程内只记一行 app.log(见 guard_observe.go)。
	guardLog *guardObservations
	// crossSiteBlockingOverride 仅供测试打开入口拦截,生产恒为 false
	// (开关以 crossSiteBlockingEnabled 为准)。
	crossSiteBlockingOverride bool
	// pathLog 让清单外路径的每种组合进程内只记一行 app.log(见 path_observe.go)。
	pathLog *pathObservations
	// droppedToolsLog 让转换路径剔除的每组工具类型进程内只记一行 app.log(见 dropped_tools.go)。
	droppedToolsLog *droppedToolObservations
}

func NewHost(configs *serverconfig.Manager) (*Host, error) {
	if configs == nil {
		return nil, fmt.Errorf("relay 需要配置管理器")
	}
	host := &Host{
		configs: configs,
		// 无总超时;流空闲兜底在 forward 路径接入 providerStreamIdleTimeout,
		// 与 anthropic 出口适配器同一套语义。
		upstream:        netproxy.NewHTTPClient(0),
		listenAddr:      configs.Current().RelayListenAddr,
		lastRequestUnix: map[string]int64{},
		diag:            reqdiag.Default(),
		guardLog:        newGuardObservations(logger.Infof),
		pathLog:         newPathObservations(logger.Infof),
		droppedToolsLog: newDroppedToolObservations(logger.Infof),
	}
	if transport, ok := host.upstream.Transport.(*http.Transport); ok {
		transport.DisableCompression = true
	}
	mux := http.NewServeMux()
	mux.HandleFunc(healthPath, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	host.registerRoutes(mux)
	host.mux = mux
	return host, nil
}

// SetUsageObserver swaps the process-local nonblocking capture boundary.
func (host *Host) SetUsageObserver(observer *UsageObserver) {
	if host != nil {
		host.usageObserver.Store(observer)
	}
}

// registerRoutes 挂载客户端路由;Task 4/5 在此追加 /claude/ 与 /codex/。
func (host *Host) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc(claudeRoutePrefix, host.handleClaude)
	mux.HandleFunc(codexRoutePrefix, host.handleCodex)
}

func (host *Host) ListenAddr() string {
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.listenAddr
}

func (host *Host) BaseURL() string {
	listenAddr := strings.TrimSpace(host.ListenAddr())
	if listenAddr == "" {
		return ""
	}
	return "http://" + listenAddr
}

func (host *Host) IsRunning() bool {
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.httpServer != nil
}

func (host *Host) Start() error {
	if host == nil {
		return fmt.Errorf("relay host is nil")
	}
	addr := strings.TrimSpace(host.startAddrOverride)
	if addr == "" {
		addr = host.configs.Current().RelayListenAddr
	}
	host.runMu.Lock()
	defer host.runMu.Unlock()
	if host.httpServer != nil {
		return fmt.Errorf("relay 已在运行")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		host.lastRunErr = fmt.Errorf("监听中继地址 %s 失败: %w", addr, err)
		return host.lastRunErr
	}
	listenAddr := listener.Addr().String()
	httpServer := &http.Server{
		// 监听入口经 guard(跨站防护);InProcessHealthCheck 仍直调 host.mux。
		Handler:           host.serverHandler(listenAddr),
		ReadHeaderTimeout: 10 * time.Second,
	}
	host.listenAddr = listenAddr
	host.httpServer = httpServer
	host.lastRunErr = nil
	logger.Infof("relay 监听成功 listen_addr=%s", host.listenAddr)
	go func(serverInstance *http.Server, serverListener net.Listener) {
		if err := serverInstance.Serve(serverListener); err != nil && err != http.ErrServerClosed {
			host.runMu.Lock()
			if host.httpServer == serverInstance {
				host.httpServer = nil
			}
			host.lastRunErr = fmt.Errorf("relay 在 %s 上异常退出: %w", serverListener.Addr().String(), err)
			host.runMu.Unlock()
			logger.Errorf("%v", host.lastRunErr)
		}
	}(httpServer, listener)
	return nil
}

func (host *Host) Stop(ctx context.Context) error {
	if host == nil {
		return nil
	}
	host.runMu.Lock()
	serverInstance := host.httpServer
	host.httpServer = nil
	host.runMu.Unlock()
	if serverInstance == nil {
		return nil
	}
	return serverInstance.Shutdown(ctx)
}

// idleTimeout 返回流空闲超时:测试 override 优先,否则读配置热加载值。
func (host *Host) idleTimeout(ctx context.Context) time.Duration {
	if host.idleTimeoutOverride > 0 {
		return host.idleTimeoutOverride
	}
	return host.configs.ProviderStreamIdleTimeout(ctx)
}

// markClientRequest 记录客户端最近一次经过中继的请求时间。
func (host *Host) markClientRequest(clientID string) {
	host.activityMu.Lock()
	host.lastRequestUnix[clientID] = time.Now().Unix()
	host.activityMu.Unlock()
}

// LastRequestUnix 返回客户端最近一次请求的 Unix 秒;0 表示尚无请求。
func (host *Host) LastRequestUnix(clientID string) int64 {
	if host == nil {
		return 0
	}
	host.activityMu.RLock()
	defer host.activityMu.RUnlock()
	return host.lastRequestUnix[clientID]
}

func (host *Host) InProcessHealthCheck() error {
	if host == nil || host.mux == nil {
		return fmt.Errorf("relay handler is nil")
	}
	request := httptest.NewRequest(http.MethodGet, "http://inprocess"+healthPath, nil)
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		return fmt.Errorf("relay in-process health status %d", recorder.Code)
	}
	return nil
}
