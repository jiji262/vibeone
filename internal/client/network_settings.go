package client

import (
	"fmt"
	"sync"

	"cursor/internal/appdata"
	"cursor/internal/logger"
	"cursor/internal/netproxy"
)

// NetworkProxySettings 是设置页「网络」小节的全局代理设置。
// Mode 为 system(跟随系统,默认)/ manual(手动)/ direct(直连);URL 只在 manual 时生效,
// 不含凭据——带账号密码的地址会被拒绝。
type NetworkProxySettings struct {
	Mode string `json:"mode"`
	URL  string `json:"url,omitempty"`
}

var (
	// networkSettingsMu 让「写盘 + 生效」成为一步,两次保存不会交错成磁盘与内存不一致。
	networkSettingsMu sync.Mutex
	// networkSettingsFilePath 是 network.json 的位置;测试替换成临时目录。
	networkSettingsFilePath = appdata.NetworkSettingsFilePath
)

// GetNetworkProxySettings 返回内存里的当前代理设置,不读盘。
func (s *ProxyService) GetNetworkProxySettings() NetworkProxySettings {
	current := netproxy.CurrentSettings()
	return NetworkProxySettings{Mode: current.Mode, URL: current.URL}
}

// SetNetworkProxySettings 校验后先写 network.json 再生效;任何一步失败都保持原设置并返回原设置。
func (s *ProxyService) SetNetworkProxySettings(input NetworkProxySettings) (NetworkProxySettings, error) {
	networkSettingsMu.Lock()
	defer networkSettingsMu.Unlock()
	normalized, err := netproxy.NormalizeSettings(netproxy.Settings{Mode: input.Mode, URL: input.URL})
	if err != nil {
		return s.GetNetworkProxySettings(), err
	}
	if err := netproxy.SaveSettingsFile(networkSettingsFilePath(), normalized); err != nil {
		logger.Errorf("保存网络代理设置失败: %v", err)
		return s.GetNetworkProxySettings(), fmt.Errorf("保存网络代理设置失败: %w", err)
	}
	if err := netproxy.SetManualProxy(normalized); err != nil {
		return s.GetNetworkProxySettings(), err
	}
	logger.Infof("网络代理设置已更新: mode=%s", normalized.Mode)
	s.emitState()
	return NetworkProxySettings{Mode: normalized.Mode, URL: normalized.URL}, nil
}
