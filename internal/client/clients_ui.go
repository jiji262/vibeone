package client

import (
	"os"
	"path/filepath"

	serverconfig "cursor/internal/backend/server/config"
)

// ClientUIStatus 是「客户端接入」界面所需的只读事实:安装探测 + 中继活跃度。
// 接管态(applied/漂移)由接管引擎(Plan 2)单独上报,这里刻意不重复。
type ClientUIStatus struct {
	// ClientID 表示客户端固定标识(claude-code / codex)。
	ClientID string `json:"clientId"`
	// Installed 表示本机探测到客户端配置目录(~/.claude 或 ~/.codex)。
	Installed bool `json:"installed"`
	// LastRelayRequestUnix 表示该客户端最近一次经过中继的请求时间;0 = 尚无请求。
	LastRelayRequestUnix int64 `json:"lastRelayRequestUnix"`
}

// clientHomeDirName 返回客户端配置目录名,用于安装探测。
func clientHomeDirName(clientID string) string {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return ".claude"
	case serverconfig.ClientCodex:
		return ".codex"
	default:
		return ""
	}
}

// clientInstalled 探测 homeDir 下是否存在客户端配置目录(只读,不写任何文件)。
func clientInstalled(homeDir string, clientID string) bool {
	name := clientHomeDirName(clientID)
	if homeDir == "" || name == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(homeDir, name))
	return err == nil && info.IsDir()
}

// GetClientUIStatus 返回全部受支持客户端的界面只读状态。
func (s *ProxyService) GetClientUIStatus() []ClientUIStatus {
	homeDir, _ := os.UserHomeDir()
	statuses := make([]ClientUIStatus, 0, 2)
	for _, clientID := range []string{serverconfig.ClientClaudeCode, serverconfig.ClientCodex} {
		status := ClientUIStatus{
			ClientID:  clientID,
			Installed: clientInstalled(homeDir, clientID),
		}
		if s != nil && s.relayHost != nil {
			status.LastRelayRequestUnix = s.relayHost.LastRequestUnix(clientID)
		}
		statuses = append(statuses, status)
	}
	return statuses
}
