package client

import (
	"fmt"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/mitm"
	"cursor/internal/netproxy"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// GetState 用于处理与 GetState 相关的逻辑。
func (s *ProxyService) GetState() ProxyState {
	var proxySnap mitm.Snapshot
	if s.proxy != nil {
		proxySnap = s.proxy.Snapshot()
	}
	s.mu.RLock()
	lastError := s.lastError
	s.mu.RUnlock()
	backendListenAddr := ""
	backendRunning := false
	var configHealth serverconfig.ConfigHealth
	if s.backendHost != nil {
		backendListenAddr = s.backendHost.ListenAddr()
		backendRunning = s.backendHost.IsRunning()
		configHealth = s.backendHost.ConfigHealth()
	}
	relayListenAddr := ""
	relayRunning := false
	if s.relayHost != nil {
		relayListenAddr = s.relayHost.ListenAddr()
		relayRunning = s.relayHost.IsRunning()
	}
	netProxy := netproxy.CurrentStatus()
	return ProxyState{
		ListenAddr:          proxySnap.ListenAddr,
		Running:             proxySnap.Running,
		BackendListenAddr:   backendListenAddr,
		BackendRunning:      backendRunning,
		ProxyListenAddr:     proxySnap.ListenAddr,
		ProxyRunning:        proxySnap.Running,
		NetProxySource:      netProxy.Source,
		NetProxyActive:      netProxy.Active,
		NetProxyUsingSystem: netProxy.UsingSystemProxy,
		NetProxyUsingEnv:    netProxy.UsingEnvProxy,
		RelayListenAddr:     relayListenAddr,
		RelayRunning:        relayRunning,
		NetProxyHTTP:        netProxy.HTTPProxy,
		NetProxyHTTPS:       netProxy.HTTPSProxy,
		NetProxyPACIgnored:  netProxy.PACIgnored,
		NetProxyDescription: netProxy.Description,
		LastError:           lastError,
		ConfigDegraded:      configHealth.Degraded,
		ConfigError:         configHealth.Error,
		ConfigBackupPath:    configHealth.BackupPath,
		ConfigArchivedPath:  configHealth.ArchivedPath,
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
	s.lastErrorClientRestore = false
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
