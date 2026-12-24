package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/logger"
)

// StopProxy 用于处理与 StopProxy 相关的逻辑。
func (s *ProxyService) StopProxy() (ProxyState, error) {
	logger.Infof("stop service requested")
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.stopLocked()
}

// stopLocked 是停止服务的全部步骤,调用方持有 lifecycleMu。StopProxy 与全部还原共用;
// sync.Mutex 不可重入,持锁时不能再调 StopProxy,否则整个生命周期永久卡死。
func (s *ProxyService) stopLocked() (ProxyState, error) {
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
	} else if err := s.restoreCapturedClients(cfgForRestore, restoreCauseStop); err != nil {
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
	// 设置已清 = Cursor 回到直连官方，登录缓存必须同步还原成用户自己的 token。
	// 还原失败不判停机失败：没有备份时它本就是 no-op，有备份时也不该卡住停止。
	if err := trustOps.RestoreCursorAccount(s); err != nil {
		logger.Errorf("停止服务时还原 Grok Build 登录缓存失败: %v", err)
	}
	if s.backendHost != nil {
		logger.Infof("stopping embedded backend listen_addr=%s", s.backendHost.ListenAddr())
		if err := s.backendHost.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {
			return fail("stop_backend", err)
		}
	}

	if restoreErr != nil {
		restoreErr = fmt.Errorf("服务已停止，但客户端配置恢复失败: %w", restoreErr)
		s.setClientRestoreLastError(restoreErr)
	} else {
		s.setLastError(nil)
	}
	s.emitState()
	state := s.GetState()
	logger.Infof(
		"stop service completed backend_running=%t proxy_running=%t",
		state.BackendRunning,
		state.ProxyRunning,
	)
	return state, restoreErr
}

// ShutdownForQuit 在应用退出时执行完整 teardown。
// 顺序契约:先置 quitting(拒绝新启动)、取消在途启动(长阶段立即放弃),
// 再拿 lifecycleMu 等启动流程退出——teardown 与启动绝不并发交错,
// 否则会关掉启动侧刚绑定的 listener,留下半启动残骸。
func (s *ProxyService) ShutdownForQuit() {
	s.quitting.Store(true)
	s.cancelInflightStart()
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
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
	// 与 StopProxy 同理：退出后 Cursor 直连官方，不能留着我们注入的假登录态。
	if err := trustOps.RestoreCursorAccount(s); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	// 退出前尽力恢复被接管客户端;失败并入 finalErr,不阻断退出流程。
	if cfg, err := s.LoadUserConfig(); err == nil {
		if err := s.restoreCapturedClients(cfg, restoreCauseQuit); err != nil {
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
