package client

import (
	"context"
	"errors"
	"fmt"
	goruntime "runtime"
	"time"

	"cursor/internal/cursor"
	"cursor/internal/logger"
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
	// 应用已运行之后才会走到这里,摘要 sink 在此惰性启动(失败只记日志,不影响启动)。
	s.startRequestDiagnostics()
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

	if s.proxy != nil && !s.proxy.IsRunning() {
		logger.Infof("starting mitm proxy listen_addr=%s", s.proxy.Snapshot().ListenAddr)
		if err := s.proxy.Start(); err != nil {
			return fail("start_mitm_proxy", err, true)
		}
	}

	// legacy 清理是删除操作，保护用户免受已泄露私钥的影响，必须无条件执行、
	// 不设同意门。macOS 的 delete-certificate 未提权可无感执行；
	// Windows 需要 UAC，那边由 EnsureCursorCATrust 在用户点击时一并处理。
	if goruntime.GOOS == "darwin" {
		if err := cursor.EnsureLegacySharedCACertRemoved(); err != nil {
			logger.Errorf("清理旧版共享 CA 失败，继续启动: %v", err)
		}
	}

	// 证书未安装不是错误：Cursor 保持直连官方，Claude / Codex 走 18081 明文中继不受影响。
	// 跳过状态经 GetCursorCAStatus 独立表达，不写进 lastError
	// （emitState 在 Running 为真时会清空 LastError，它承载不了运行期软警告）。
	caStatus := s.collectCursorCAStatus(startCtx)
	if err := s.syncCursorProxySettings(caStatus); err != nil {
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
		"start service completed backend_listen_addr=%s proxy_listen_addr=%s",
		state.BackendListenAddr,
		state.ProxyListenAddr,
	)
	return state, nil
}

// syncCursorProxySettings 按 CA 状态处理 Cursor 代理设置，三支各不相同。
//
//   - 放行（不支持的平台 / 已信任）：写入。只有这一支的失败会中断启动。
//   - 探测失败：既不写也不清 —— 那时我们不知道真实状态，动手就是猜。
//   - 未信任：必须**清**，不能只是跳过。上次会话被强杀会留下指向 127.0.0.1:18080 的
//     settings.json，本次启动 CA 已轮换（或用户手删了证书）→ Cursor 指着一个根证书
//     不被信任的 MITM，全部 TLS 失败且没有任何自愈路径，徽标只会说「未安装证书」。
//     ClearUserProxySettings 只删自己注入的那几个 key，不会误伤用户配置。
//
// 清理失败只记日志：它是尽力而为的自愈，没有资格把启动判失败。
//
// Cursor 登录缓存的覆盖 / 还原与这三支严格同门：只有真的写了代理设置才注入，
// 清设置时必须把用户原来的登录态还回去，探测失败时两边都不动。证书没装却把
// 登录缓存换成本地假 token，等于把用户踢下官方账号却换不来任何接管能力。
func (s *ProxyService) syncCursorProxySettings(caStatus CursorCAStatus) error {
	if shouldApplyProxySettings(caStatus) {
		if err := trustOps.ApplyProxySettings(s); err != nil {
			return err
		}
		if err := trustOps.InjectCursorAccount(s); err != nil {
			logger.Errorf("注入 Cursor 本地账号失败: %v", err)
		}
		return nil
	}
	if caStatus.ProbeFailed {
		logger.Infof("CA 探测失败：既不写也不清 Cursor 代理设置，维持现状")
		return nil
	}
	logger.Infof("CA 未信任：清理 Cursor 代理设置，强制回到直连官方（状态 =%s）", DeriveCursorCAState(caStatus))
	if err := trustOps.ClearCursorSettings(s); err != nil {
		logger.Errorf("清理 Cursor 代理设置失败: %v", err)
	}
	if err := trustOps.RestoreCursorAccount(s); err != nil {
		logger.Errorf("还原 Cursor 登录缓存失败: %v", err)
	}
	return nil
}
