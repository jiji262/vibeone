package client

import (
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// logUnloadableConfig 在 backend host 建出后检查 config.yaml:无法加载时以 error 级记下原因与副本路径。
// 用户能回传的只有 app.log,只打固定文案无法诊断。
func logUnloadableConfig(health serverconfig.ConfigHealth) {
	if !health.Degraded {
		return
	}
	logger.Errorf("config.yaml 无法加载,暂按默认配置运行 error=%s backup=%s", health.Error, health.BackupPath)
}
