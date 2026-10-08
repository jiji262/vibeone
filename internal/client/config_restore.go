package client

import (
	"errors"
	"fmt"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// ConfigRestorePoint 是设置页「配置恢复点」列表的一行。
// Loadable 为 false 时(例如来自更新版本)不能恢复,ProviderCount 为 0。
type ConfigRestorePoint struct {
	ID              string `json:"id"`
	CreatedAtUnixMs int64  `json:"createdAtUnixMs"`
	ProviderCount   int    `json:"providerCount"`
	Loadable        bool   `json:"loadable"`
}

// ListConfigRestorePoints 按时间从新到旧列出配置恢复点。
func (s *ProxyService) ListConfigRestorePoints() ([]ConfigRestorePoint, error) {
	if s == nil || s.store == nil {
		return []ConfigRestorePoint{}, nil
	}
	points, err := s.store.ListRestorePoints()
	if err != nil {
		return nil, err
	}
	rows := make([]ConfigRestorePoint, 0, len(points))
	for _, point := range points {
		rows = append(rows, ConfigRestorePoint{
			ID:              point.ID,
			CreatedAtUnixMs: point.CreatedAt.UnixMilli(),
			ProviderCount:   point.ProviderCount,
			Loadable:        point.Loadable,
		})
	}
	return rows, nil
}

// RestoreConfigRestorePoint 把渠道与模型换成恢复点里的版本;客户端接管、监听地址等其余设置保持当前值,
// 免得恢复改动接管开关却不重放接管。恢复前先给当前配置留一个恢复点,之后走与界面保存相同的 SaveUserConfig。
// 恢复点读不了,或与当前设置组合后过不了校验时,拒绝且零写入。
func (s *ProxyService) RestoreConfigRestorePoint(id string) error {
	if s == nil || s.store == nil {
		return errors.New("配置存储未初始化")
	}
	point, err := s.store.ReadRestorePoint(id)
	if err != nil {
		return err
	}
	current, err := s.LoadUserConfig()
	if err != nil {
		return err
	}
	next := current
	next.Providers = point.Providers
	next.ModelAdapters = point.ModelAdapters
	if _, err := serverconfig.NormalizeConfig(next); err != nil {
		return fmt.Errorf("恢复后的配置与当前设置冲突,未做任何改动: %w", err)
	}
	if _, err := s.store.CreateRestorePoint(); err != nil {
		return fmt.Errorf("没能先给当前配置留恢复点,已取消恢复: %w", err)
	}
	if err := s.SaveUserConfig(next); err != nil {
		return err
	}
	logger.Infof("配置已从恢复点恢复 id=%s providers=%d", id, len(next.Providers))
	return nil
}
