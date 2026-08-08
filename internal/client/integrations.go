package client

import (
	"path/filepath"

	"cursor/internal/appdata"
	"cursor/internal/clients"
	"cursor/internal/logger"
)

// syncClaudeIntegrations 把 Claude 生态联动开关同步到期望状态。
// 幂等;失败只记日志不阻断服务启停——联动开关是增值能力,不该拖垮主链路。
// 桌面 App 配置只在进程启动时读取,前端需提示「重启 Claude 桌面 App 生效」(Plan 5)。
func (s *ProxyService) syncClaudeIntegrations() {
	if s == nil {
		return
	}
	cfg, err := s.LoadUserConfig()
	if err != nil {
		logger.Errorf("load config for claude integrations failed: %v", err)
		return
	}
	// integration_state.json 是我方私有接管记录(VS Code 标记删除的证据),
	// 与接管快照/备份同落 ~/.cursorhub/clients/ 子树,与用户的 ~/.claude
	// 完全隔离;备份目录由 DefaultClaudeIntegrationTargets 用同包
	// backupsDirPath() 填充(~/.cursorhub/clients/backups/),装配层不自拼。
	statePath := filepath.Join(appdata.RootDir(), "clients", "integration_state.json")
	targets, err := clients.DefaultClaudeIntegrationTargets(statePath)
	if err != nil {
		logger.Errorf("resolve claude integration targets failed: %v", err)
		return
	}
	relayBaseURL := ""
	relayRunning := false
	if s.relayHost != nil {
		relayBaseURL = s.relayHost.BaseURL()
		relayRunning = s.relayHost.IsRunning()
	}
	if err := clients.SyncClaudeIntegrations(cfg, targets, relayBaseURL, relayRunning); err != nil {
		logger.Errorf("sync claude integrations failed: %v", err)
	}
}
