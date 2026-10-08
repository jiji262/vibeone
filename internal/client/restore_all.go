package client

import (
	"errors"
	"fmt"
	goruntime "runtime"
	"strings"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
	"cursor/internal/cursor"
	"cursor/internal/logger"
)

// RestoreAllOptions 是「全部还原」的选项。
type RestoreAllOptions struct {
	// DisableBindings 对应「卸载前清理」:另外把全部接管开关与 Claude 联动关掉并保存。
	DisableBindings bool `json:"disableBindings,omitempty"`
}

// RestoreAllManaged 把 VibeOne 改过的地方全部还原(设置页「全部还原」/「卸载前清理」、激活页的还原入口)。
// 持 lifecycleMu,与启动、停止、退出串行;服务在运行时先走停止服务的同一套步骤。之后按快照条目逐个
// 恢复客户端、不看接管开关;再按值清理 Cursor 代理设置、还原 Cursor 登录缓存与 Claude 联动。
// 不经授权闸门,主路径不读 config.yaml。证书移除会弹系统授权框,从不在这里做。
// 各步失败互不阻断,错误汇总返回;返回值是还原之后的托管清单。
func (s *ProxyService) RestoreAllManaged(opts RestoreAllOptions) (ManagedFootprint, error) {
	logger.Infof("restore all managed requested disable_bindings=%t", opts.DisableBindings)
	err := s.restoreAllSerialized(opts)
	if err != nil {
		logger.Errorf("restore all managed finished with errors err=%v", err)
	} else {
		logger.Infof("restore all managed completed")
	}
	s.emitState()
	return s.GetManagedFootprint(), err
}

// restoreAllSerialized 在 lifecycleMu 内执行全部还原。用 defer 释放:中途 panic(Wails 绑定调用会
// recover)也不能把锁永久占住,否则之后的启动、停止、退出全部卡死。
func (s *ProxyService) restoreAllSerialized(opts RestoreAllOptions) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.restoreAllLocked(opts)
}

func (s *ProxyService) restoreAllLocked(opts RestoreAllOptions) error {
	var finalErr error
	if opts.DisableBindings {
		finalErr = s.disableAllTakeoverSwitches()
	}
	wasRunning := s.serviceActive()
	if wasRunning {
		// 停服里的客户端恢复失败不在这里计:下面按快照条目再还原一次,失败会如实报。
		if _, err := s.stopLocked(); err != nil && s.serviceActive() {
			finalErr = errors.Join(finalErr, fmt.Errorf("停止服务失败: %w", err))
		}
	}
	finalErr = errors.Join(finalErr, s.restoreAllClients(), s.restoreCursorFootprint(), s.restoreClaudeIntegrationsOff())
	// 停服时记下的「客户端配置恢复失败」已被上面的重试取代,全部成功就清掉。服务原本就停着时只清这一类,
	// 别的错误(例如自启失败的原因)不归全部还原管。
	if finalErr == nil {
		if wasRunning {
			s.setLastError(nil)
		} else {
			s.clearClientRestoreLastError()
		}
	}
	return finalErr
}

// setClientRestoreLastError 记下停服时的客户端配置恢复失败并标明出处,与 setLastError 写出的文本相同;
// 同一把锁内写两个字段,不会把出处标到别人刚写的错误上。
func (s *ProxyService) setClientRestoreLastError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastError, s.lastErrorClientRestore = strings.TrimSpace(err.Error()), true
}

// clearClientRestoreLastError 只在 lastError 是客户端配置恢复失败时清掉它。
func (s *ProxyService) clearClientRestoreLastError() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastErrorClientRestore {
		s.lastError, s.lastErrorClientRestore = "", false
	}
}

// serviceActive:任一服务实例在运行即视为运行中(半启动态也要先停)。
func (s *ProxyService) serviceActive() bool {
	return (s.proxy != nil && s.proxy.IsRunning()) ||
		(s.relayHost != nil && s.relayHost.IsRunning()) ||
		(s.backendHost != nil && s.backendHost.IsRunning())
}

// retireStaleClientSnapshot 是测试缝,生产即 clientsengine.RetireStaleSnapshot。
var retireStaleClientSnapshot = clientsengine.RetireStaleSnapshot

// restoreAllClients 逐个客户端还原,不看接管开关。
func (s *ProxyService) restoreAllClients() error {
	var finalErr error
	for _, clientID := range managedClientIDs() {
		err := s.restoreClientForAll(clientID)
		if errors.Is(err, errOverlayComposerMissing) {
			return fmt.Errorf("用量统计组件没有就绪,Claude Code 与 Codex 的配置暂时无法自动还原;接管前的快照在 %s,可以手工取回: %w",
				appdata.UsageClientOriginalRootPath(), err)
		}
		if err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("还原 %s 失败: %w", clientID, err))
		}
	}
	return finalErr
}

// restoreClientForAll 先认陈旧条目(live 已不含我方值):只把旧快照挪进归档、丢掉条目,live 一个字节
// 不动——拿它恢复会用接管前的旧文件盖掉用户之后的改动(例如重新登录写入的 auth.json)。其余情况
// 有条目就按条目恢复并丢弃条目;没有条目时只在 live 有无歧义的接管证据时交给无快照恢复——与
// 「停用接管」同一套判据。
func (s *ProxyService) restoreClientForAll(clientID string) error {
	unlock := s.clientTakeoverLocks.lock(clientID)
	defer unlock()
	retired, err := retireStaleClientSnapshot(clientID)
	if retired {
		if err == nil {
			logger.Infof("陈旧的接管快照条目已归档并丢弃,live 未改动 client=%s", clientID)
		}
		return err
	}
	_, err = s.restoreClientLocked(clientID, clientsengine.RestoreKeepExternal, restoreCauseRestoreAll)
	return err
}

// restoreCursorFootprint 清 NODE_EXTRA_CA_CERTS(与停服同一步)、按值清理代理设置、还原登录缓存。
// 登录缓存没有备份时是空操作。
func (s *ProxyService) restoreCursorFootprint() error {
	var finalErr error
	if goruntime.GOOS == "darwin" {
		if err := cursorClearSystemNodeExtraCACerts(); err != nil {
			finalErr = fmt.Errorf("清理 NODE_EXTRA_CA_CERTS 失败: %w", err)
		}
	}
	if _, err := cursor.ClearInjectedProxySettings(s.cursorProxyListenAddr()); err != nil {
		finalErr = errors.Join(finalErr, fmt.Errorf("清理 Cursor 代理设置失败: %w", err))
	}
	if err := trustOps.RestoreCursorAccount(s); err != nil {
		finalErr = errors.Join(finalErr, fmt.Errorf("还原 Cursor 登录缓存失败: %w", err))
	}
	return finalErr
}

// restoreClaudeIntegrationsOff 按「接管未生效」同步一次联动:VS Code 标记与桌面 App profile 只在
// 我方写过时还原,跳过引导的标记不动。传空配置,不读 config.yaml。
func (s *ProxyService) restoreClaudeIntegrationsOff() error {
	targets, err := clientsengine.DefaultClaudeIntegrationTargets(appdata.UsageClientIntegrationStatePath())
	if err != nil {
		return fmt.Errorf("定位 Claude 联动文件失败: %w", err)
	}
	unlock := s.clientTakeoverLocks.lock(serverconfig.ClientClaudeCode)
	defer unlock()
	if err := clientsengine.SyncClaudeIntegrations(serverconfig.Config{}, targets, "", false); err != nil {
		return fmt.Errorf("还原 Claude 联动失败: %w", err)
	}
	return nil
}

// disableAllTakeoverSwitches 关掉全部接管开关与联动并保存。config.yaml 无法加载时不保存——保存会覆盖
// 用户正在修的原文;此时只还原文件,开关留给用户修好配置后处理。降级态下 LoadUserConfig 不报错、
// 返回上次可用的配置,所以还要单独看降级态。
func (s *ProxyService) disableAllTakeoverSwitches() error {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return fmt.Errorf("读取配置失败,接管开关没有关闭: %w", err)
	}
	if s.backendHost != nil && s.backendHost.ConfigHealth().Degraded {
		return errors.New("config.yaml 无法加载,接管开关没有关闭(保存会覆盖这份文件);修好它后再点一次「卸载前清理」")
	}
	changed := false
	for clientID, binding := range cfg.Clients {
		if !binding.Enabled && binding.Integrations == (serverconfig.ClientIntegrationsConfig{}) {
			continue
		}
		binding.Enabled = false
		binding.Integrations = serverconfig.ClientIntegrationsConfig{}
		cfg.Clients[clientID] = binding
		changed = true
	}
	if !changed {
		return nil
	}
	if err := s.SaveUserConfig(cfg); err != nil {
		return fmt.Errorf("保存配置失败,接管开关没有关闭: %w", err)
	}
	return nil
}
