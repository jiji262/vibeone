package bridge

import "cursor/internal/client"

// ConfigRestorePoint 是设置页「配置恢复点」列表一行的 DTO。
type ConfigRestorePoint = client.ConfigRestorePoint

// ListConfigRestorePoints 按时间从新到旧列出配置恢复点。
func (s *ProxyService) ListConfigRestorePoints() ([]ConfigRestorePoint, error) {
	return s.core.ListConfigRestorePoints()
}

// RestoreConfigRestorePoint 把渠道与模型换成恢复点里的版本,其余设置保持当前值。
func (s *ProxyService) RestoreConfigRestorePoint(id string) error {
	return s.core.RestoreConfigRestorePoint(id)
}

// ExportConfig 弹系统保存框,把渠道与模型导出成不含凭据的 JSON;返回写入路径,取消时为空串。
func (s *ProxyService) ExportConfig() (string, error) {
	return s.core.ExportConfig()
}
