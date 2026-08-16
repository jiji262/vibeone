package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/cursor"
	"cursor/internal/logger"
	localruntime "cursor/internal/runtime"
)

// StartProxy 用于处理与 StartProxy 相关的逻辑。
func (s *ProxyService) StartProxy() (ProxyState, error) {
	logger.Infof("start service requested config_path=%s logs_root=%s", s.configPath, s.logsRoot)
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	// 退出置位可能发生在本调用排队等锁期间(ShutdownForQuit 先置位再拿锁),
	// 拿到锁后必须重查,否则会在 teardown 之后把服务重新拉起来。
	if s.quitting.Load() {
		err := errors.New("应用正在退出，取消启动")
		logger.Errorf("start service failed step=quitting err=%v", err)
		return s.GetState(), err
	}
	startCtx, cancelStart := context.WithCancel(context.Background())
	s.registerStartCancel(cancelStart)
	defer func() {
		s.clearStartCancel()
		cancelStart()
	}()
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
		if err := s.backendHost.Start(startCtx); err != nil {
			return fail("start_backend", err, false)
		}
	} else {
		logger.Infof("embedded backend already running listen_addr=%s", s.backendHost.ListenAddr())
	}
	healthCtx, healthCancel := context.WithTimeout(startCtx, backendReadyTimeout)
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
