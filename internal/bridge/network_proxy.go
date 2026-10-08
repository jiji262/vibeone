package bridge

import "cursor/internal/client"

// NetworkProxySettings 是设置页「网络」小节的全局代理设置 DTO。
type NetworkProxySettings = client.NetworkProxySettings

// GetNetworkProxySettings 返回当前全局代理设置(跟随系统 / 手动 / 直连)。
func (s *ProxyService) GetNetworkProxySettings() NetworkProxySettings {
	return s.core.GetNetworkProxySettings()
}

// SetNetworkProxySettings 校验、保存并应用全局代理设置,返回生效后的设置。
func (s *ProxyService) SetNetworkProxySettings(settings NetworkProxySettings) (NetworkProxySettings, error) {
	return s.core.SetNetworkProxySettings(settings)
}
