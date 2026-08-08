package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cursor/internal/cursor"
	"cursor/internal/logger"
	"cursor/internal/mitm"
	"cursor/internal/netproxy"
	localruntime "cursor/internal/runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ProxyState 定义了当前模块中的 ProxyState 类型。
type ProxyState struct {
	// ListenAddr 保留旧字段兼容前端缓存，实际值等于 proxyListenAddr。
	ListenAddr string `json:"listenAddr"`
	// Running 保留旧字段兼容前端缓存，实际值等于 proxyRunning。
	Running bool `json:"running"`
	// BackendListenAddr 表示嵌入式 backend 监听地址。
	BackendListenAddr string `json:"backendListenAddr"`
	// BackendRunning 表示嵌入式 backend 是否已启动。
	BackendRunning bool `json:"backendRunning"`
	// ProxyListenAddr 表示 MITM 代理监听地址。
	ProxyListenAddr string `json:"proxyListenAddr"`
	// ProxyRunning 表示 MITM 代理是否已启动。
	ProxyRunning bool `json:"proxyRunning"`
	// CursorSettingsApplied 表示宿主代理设置是否已注入。
	CursorSettingsApplied bool `json:"cursorSettingsApplied"`
	// NetProxySource 表示当前出站网络代理来源：system/env/direct。
	NetProxySource string `json:"netProxySource"`
	// NetProxyActive 表示当前出站网络代理是否启用。
	NetProxyActive bool `json:"netProxyActive"`
	// NetProxyUsingSystem 表示当前出站网络代理是否来自操作系统代理。
	NetProxyUsingSystem bool `json:"netProxyUsingSystem"`
	// NetProxyUsingEnv 表示当前出站网络代理是否来自环境变量。
	NetProxyUsingEnv bool `json:"netProxyUsingEnv"`
	// RelayListenAddr 表示 CLI 客户端中继监听地址。
	RelayListenAddr string `json:"relayListenAddr"`
	// RelayRunning 表示 CLI 客户端中继是否已启动。
	RelayRunning bool `json:"relayRunning"`
	// NetProxyHTTP 表示当前 HTTP 代理地址，已移除凭据。
	NetProxyHTTP string `json:"netProxyHttp"`
	// NetProxyHTTPS 表示当前 HTTPS 代理地址，已移除凭据。
	NetProxyHTTPS string `json:"netProxyHttps"`
	// NetProxyPACIgnored 表示检测到 PAC/自动代理但本轮按直连处理。
	NetProxyPACIgnored bool `json:"netProxyPacIgnored"`
	// NetProxyDescription 表示当前出站网络代理摘要，已移除凭据。
	NetProxyDescription string `json:"netProxyDescription"`
	// LastError 表示当前声明中的 LastError。
	LastError string `json:"lastError"`
}

// StartProxy 用于处理与 StartProxy 相关的逻辑。
func (s *ProxyService) StartProxy() (ProxyState, error) {
	logger.Infof("start service requested config_path=%s logs_root=%s", s.configPath, s.logsRoot)
	// rollback=true 时把本轮已启动的 proxy/relayHost/backendHost 全部停掉,
	// 避免半启动态无法通过 UI 停止(只有 backendHost 已起、后续步骤才失败时
	// 才有实际资源要停;Stop() 对未运行的服务是安全的空操作,见各 Host.Stop 实现)。
	fail := func(step string, err error, rollback bool) (ProxyState, error) {
		logger.Errorf("start service failed step=%s err=%v", step, err)
		if rollback {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer stopCancel()
			if s.proxy != nil {
				_ = s.proxy.Stop(stopCtx)
			}
			if s.relayHost != nil {
				_ = s.relayHost.Stop(stopCtx)
			}
			if s.backendHost != nil {
				_ = s.backendHost.Stop(stopCtx)
			}
		}
		s.setLastError(err)
		s.emitState()
		return s.GetState(), err
	}
	// 授权闸门：自启动、托盘、界面三个入口都汇聚到这里，只需拦这一处。
	if s.license != nil && !s.license.Activated() {
		return fail("license_gate", errors.New("尚未激活，请先输入激活码"), false)
	}
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return fail("load_user_config", err, false)
	}
	if err := s.ensureBackendHost(); err != nil {
		return fail("ensure_backend_host", err, false)
	}
	if !s.backendHost.IsRunning() {
		logger.Infof("starting embedded backend listen_addr=%s", s.backendHost.ListenAddr())
		if err := s.backendHost.Start(); err != nil {
			return fail("start_backend", err, false)
		}
	} else {
		logger.Infof("embedded backend already running listen_addr=%s", s.backendHost.ListenAddr())
	}
	healthCtx, healthCancel := context.WithTimeout(context.Background(), backendReadyTimeout)
	defer healthCancel()
	if err := s.waitForBackend(healthCtx); err != nil {
		return fail("wait_backend_ready", err, false)
	}
	logger.Infof("embedded backend ready listen_addr=%s", s.backendHost.ListenAddr())
	if err := s.ensureRelayHost(); err != nil {
		return fail("ensure_relay_host", err, true)
	}
	if s.relayHost != nil && !s.relayHost.IsRunning() {
		logger.Infof("starting relay listen_addr=%s", s.relayHost.ListenAddr())
		if err := s.relayHost.Start(); err != nil {
			return fail("start_relay", err, true)
		}
	}
	if err := s.ensureProxy(cfg); err != nil {
		return fail("ensure_proxy", err, true)
	}

	// 启动时注入账号信息
	if err := cursor.InjectCursorUserInfo(localruntime.InjectAccountEmail, localruntime.InjectAuthToken); err != nil {
		logger.Errorf("injectCursorUserInfo failed: %v", err)
		// 不阻断启动，仅记录日志
	}

	if s.proxy != nil && !s.proxy.IsRunning() {
		logger.Infof("starting mitm proxy listen_addr=%s", s.proxy.Snapshot().ListenAddr)
		if err := s.proxy.Start(); err != nil {
			return fail("start_mitm_proxy", err, true)
		}
	}

	if err := s.ApplyCursorSettings(); err != nil {
		startErr := fmt.Errorf("服务已启动，但注入 Cursor 配置失败: %w", err)
		return fail("apply_cursor_settings", startErr, true)
	}

	s.syncClaudeIntegrations()

	// 服务链路全部就绪后再接管 CLI 客户端:幂等重放,兼作崩溃残留自愈(spec §4.5-1)。
	// 单个客户端文件损坏不拉垮整个服务启动(Cursor 主链路无辜),只降级为 lastError。
	if takeoverErr := s.applyEnabledClients(cfg); takeoverErr != nil {
		logger.Errorf("apply client takeover failed err=%v", takeoverErr)
		s.setLastError(fmt.Errorf("服务已启动，但客户端接管未完全生效: %w", takeoverErr))
	} else {
		s.setLastError(nil)
	}
	s.emitState()
	state := s.GetState()
	logger.Infof(
		"start service completed backend_listen_addr=%s proxy_listen_addr=%s cursor_settings_applied=%t",
		state.BackendListenAddr,
		state.ProxyListenAddr,
		state.CursorSettingsApplied,
	)
	return state, nil
}

// StopProxy 用于处理与 StopProxy 相关的逻辑。
func (s *ProxyService) StopProxy() (ProxyState, error) {
	logger.Infof("stop service requested")
	fail := func(step string, err error) (ProxyState, error) {
		logger.Errorf("stop service failed step=%s err=%v", step, err)
		s.setLastError(err)
		s.emitState()
		return s.GetState(), err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if s.proxy != nil && s.proxy.IsRunning() {
		logger.Infof("stopping mitm proxy listen_addr=%s", s.proxy.Snapshot().ListenAddr)
		if err := s.proxy.Stop(ctx); err != nil {
			return fail("stop_mitm_proxy", err)
		}
	}

	// 先把被接管客户端恢复原始快照,再停 relay:恢复期间 relay 仍在,
	// 客户端最后的在途请求不至于打到已关闭端口。不翻 Enabled 开关,
	// 下次启动按开关重新接管(「停用接管」走 RestoreClientTakeover)。
	// 恢复失败(含 manifest 损坏)刻意不走 fail():与 ShutdownForQuit 相同的
	// 降级语义——继续停机流程,错误收进 restoreErr 最后落 lastError。
	// 否则会卡死在「MITM 已停、relay 未停、Cursor 设置未清」的半停机状态,
	// 且 manifest 损坏时重试永远失败,用户连停止服务都做不到。
	var restoreErr error
	if cfgForRestore, cfgErr := s.LoadUserConfig(); cfgErr != nil {
		restoreErr = fmt.Errorf("读取配置失败，跳过客户端恢复: %w", cfgErr)
	} else if err := s.restoreCapturedClients(cfgForRestore); err != nil {
		restoreErr = err
	}
	if restoreErr != nil {
		logger.Errorf("restore clients on stop failed err=%v", restoreErr)
	}

	if s.relayHost != nil && s.relayHost.IsRunning() {
		logger.Infof("stopping relay listen_addr=%s", s.relayHost.ListenAddr())
		if err := s.relayHost.Stop(ctx); err != nil {
			return fail("stop_relay", err)
		}
	}

	s.syncClaudeIntegrations()

	if err := s.ClearCursorSettings(); err != nil {
		return fail("clear_cursor_settings", err)
	}
	if s.backendHost != nil {
		logger.Infof("stopping embedded backend listen_addr=%s", s.backendHost.ListenAddr())
		if err := s.backendHost.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {
			return fail("stop_backend", err)
		}
	}

	if restoreErr != nil {
		restoreErr = fmt.Errorf("服务已停止，但客户端配置恢复失败: %w", restoreErr)
		s.setLastError(restoreErr)
	} else {
		s.setLastError(nil)
	}
	s.emitState()
	state := s.GetState()
	logger.Infof(
		"stop service completed backend_running=%t proxy_running=%t cursor_settings_applied=%t",
		state.BackendRunning,
		state.ProxyRunning,
		state.CursorSettingsApplied,
	)
	return state, restoreErr
}

// GetState 用于处理与 GetState 相关的逻辑。
func (s *ProxyService) GetState() ProxyState {
	var proxySnap mitm.Snapshot
	if s.proxy != nil {
		proxySnap = s.proxy.Snapshot()
	}
	s.mu.RLock()
	lastError := s.lastError
	cursorSettingsApplied := s.cursorSettingsApplied
	s.mu.RUnlock()
	backendListenAddr := ""
	backendRunning := false
	if s.backendHost != nil {
		backendListenAddr = s.backendHost.ListenAddr()
		backendRunning = s.backendHost.IsRunning()
	}
	relayListenAddr := ""
	relayRunning := false
	if s.relayHost != nil {
		relayListenAddr = s.relayHost.ListenAddr()
		relayRunning = s.relayHost.IsRunning()
	}
	netProxy := netproxy.CurrentStatus()
	return ProxyState{
		ListenAddr:            proxySnap.ListenAddr,
		Running:               proxySnap.Running,
		BackendListenAddr:     backendListenAddr,
		BackendRunning:        backendRunning,
		ProxyListenAddr:       proxySnap.ListenAddr,
		ProxyRunning:          proxySnap.Running,
		CursorSettingsApplied: cursorSettingsApplied,
		NetProxySource:        netProxy.Source,
		NetProxyActive:        netProxy.Active,
		NetProxyUsingSystem:   netProxy.UsingSystemProxy,
		NetProxyUsingEnv:      netProxy.UsingEnvProxy,
		RelayListenAddr:       relayListenAddr,
		RelayRunning:          relayRunning,
		NetProxyHTTP:          netProxy.HTTPProxy,
		NetProxyHTTPS:         netProxy.HTTPSProxy,
		NetProxyPACIgnored:    netProxy.PACIgnored,
		NetProxyDescription:   netProxy.Description,
		LastError:             lastError,
	}
}

// ClearLastError 用于处理与 ClearLastError 相关的逻辑。
func (s *ProxyService) ClearLastError() ProxyState {
	s.setLastError(nil)
	s.emitState()
	return s.GetState()
}

// SetBaseURL 用于处理与 SetBaseURL 相关的逻辑。
func (s *ProxyService) SetBaseURL(baseURL string) (ProxyState, error) {
	_ = strings.TrimSpace(baseURL)
	err := fmt.Errorf("backend/proxy 地址已固定，不再支持直接修改 baseURL")
	s.setLastError(err)
	s.emitState()
	return s.GetState(), err
}

// setLastError 用于处理与 setLastError 相关的逻辑。
func (s *ProxyService) setLastError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.lastError = ""
		return
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		msg = "unknown error"
	}
	s.lastError = msg
}

// emitState 用于处理与 emitState 相关的逻辑。
func (s *ProxyService) emitState() {
	app := application.Get()
	if app == nil {
		return
	}
	state := s.GetState()
	if state.Running {
		state.LastError = ""
	}
	app.Event.Emit("proxy:state", state)
}

// ShutdownForQuit 用于处理与 ShutdownForQuit 相关的逻辑。
func (s *ProxyService) ShutdownForQuit() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var finalErr error

	if s.proxy != nil {
		if err := s.proxy.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {
			finalErr = err
		}
	}
	if err := s.ClearCursorSettings(); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	// 退出前尽力恢复被接管客户端;失败并入 finalErr,不阻断退出流程。
	if cfg, err := s.LoadUserConfig(); err == nil {
		if err := s.restoreCapturedClients(cfg); err != nil {
			finalErr = errors.Join(finalErr, err)
		}
	}
	if s.relayHost != nil {
		if err := s.relayHost.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {
			finalErr = errors.Join(finalErr, err)
		}
	}
	s.syncClaudeIntegrations()
	if s.backendHost != nil {
		if err := s.backendHost.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {
			finalErr = errors.Join(finalErr, err)
		}
	}
	if s.cursorAccount != nil {
		s.cursorAccount.Shutdown()
	}
	if finalErr != nil {
		s.setLastError(finalErr)
	}
}

func (s *ProxyService) setCursorSettingsApplied(applied bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursorSettingsApplied = applied
}
