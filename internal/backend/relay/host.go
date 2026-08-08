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
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
	"cursor/internal/netproxy"
)

const healthPath = "/healthz"

type Host struct {
	configs  *serverconfig.Manager
	upstream *http.Client
	mux      http.Handler

	runMu      sync.RWMutex
	httpServer *http.Server
	listenAddr string
	lastRunErr error

	// startAddrOverride 仅供测试注入 127.0.0.1:0,绕过配置层端口校验。
	startAddrOverride string
}

func NewHost(configs *serverconfig.Manager) (*Host, error) {
	if configs == nil {
		return nil, fmt.Errorf("relay 需要配置管理器")
	}
	host := &Host{
		configs: configs,
		// 无总超时;流空闲兜底(接入 providerStreamIdleTimeout)留待 Plan 2,
		// 当前依赖客户端侧超时与请求 context 取消。
		upstream:   netproxy.NewHTTPClient(0),
		listenAddr: configs.Current().RelayListenAddr,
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

// registerRoutes 挂载客户端路由;Task 4/5 在此追加 /claude/ 与 /codex/。
func (host *Host) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/claude/", host.handleClaude)
	mux.HandleFunc("/codex/", host.handleCodex)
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
	httpServer := &http.Server{
		Handler:           host.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	host.listenAddr = listener.Addr().String()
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
