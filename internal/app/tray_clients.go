package app

import (
	serverconfig "cursor/internal/backend/server/config"
	bridge "cursor/internal/bridge"
	"cursor/internal/logger"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// compatibleProviders 过滤客户端可绑定的协议兼容 Provider(V1 无协议互转)。
func compatibleProviders(providers []serverconfig.ProviderConfig, clientID string) []serverconfig.ProviderConfig {
	wantType := serverconfig.ClientProviderType(clientID)
	if wantType == "" {
		return nil
	}
	matched := make([]serverconfig.ProviderConfig, 0, len(providers))
	for _, provider := range providers {
		if provider.Type == wantType {
			matched = append(matched, provider)
		}
	}
	return matched
}

// trayNoProviderLabel 返回「没有协议匹配的渠道」占位项的四语言文案。
// 客户端名与 Provider 显示名是专有名词/用户自由文本,不做翻译。
func trayNoProviderLabel(locale string) string {
	if locale == "en-US" {
		return "No provider with a matching protocol"
	} else if locale == "ja-JP" {
		return "プロトコルが一致するプロバイダーがありません"
	} else if locale == "ru-RU" {
		return "Нет провайдера с подходящим протоколом"
	}
	return "没有协议匹配的渠道"
}

// rebuildTrayClientSubmenus 按最新配置重建每客户端的 Provider 勾选子菜单。
// 整组重建而非逐项 SetChecked:切换要同时取消旧选中项,重建最不易漏态;
// 点击即改 PrimaryProviderID 并保存,relay 按 ID 寻址,下一请求即走新渠道(热切)。
func rebuildTrayClientSubmenus(proxyService *bridge.ProxyService, submenus map[string]*application.Menu, locale string) {
	cfg, err := proxyService.LoadUserConfig()
	if err != nil {
		logger.Errorf("托盘读取配置失败: %v", err)
		return
	}
	for clientID, submenu := range submenus {
		submenu.Clear()
		binding := cfg.Clients[clientID]
		providers := compatibleProviders(cfg.Providers, clientID)
		if len(providers) == 0 {
			submenu.Add(trayNoProviderLabel(locale)).SetEnabled(false)
			continue
		}
		for _, provider := range providers {
			providerID := provider.ID
			targetClientID := clientID
			item := submenu.AddCheckbox(provider.DisplayName, providerID == binding.PrimaryProviderID)
			item.OnClick(func(_ *application.Context) {
				switchTrayClientPrimary(proxyService, targetClientID, providerID)
			})
		}
	}
}

// switchTrayClientPrimary 把客户端主 Provider 切到指定 ID 并保存。
// SaveUserConfig 会广播 user-config:changed,runner 的订阅随之重建子菜单刷新勾选。
func switchTrayClientPrimary(proxyService *bridge.ProxyService, clientID string, providerID string) {
	cfg, err := proxyService.LoadUserConfig()
	if err != nil {
		logger.Errorf("托盘切换读取配置失败: %v", err)
		return
	}
	if cfg.Clients == nil {
		cfg.Clients = map[string]serverconfig.ClientBindingConfig{}
	}
	binding := cfg.Clients[clientID]
	binding.PrimaryProviderID = providerID
	cfg.Clients[clientID] = binding
	if err := proxyService.SaveUserConfig(cfg); err != nil {
		logger.Errorf("托盘切换主 Provider 失败 client=%s err=%v", clientID, err)
	}
}
