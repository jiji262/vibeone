package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// errRestorePointNotFound 覆盖 ID 非法与文件不存在两种情况:ID 只能是 19 位数字,读不到恢复点以外的文件。
var errRestorePointNotFound = errors.New("恢复点不存在")

// ListRestorePoints 按时间从新到旧列出恢复点;读不了的(例如来自更新版本)标成不可恢复。
func (store *Store) ListRestorePoints() ([]RestorePoint, error) {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return []RestorePoint{}, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	files, err := store.restorePointFilesLocked()
	if err != nil {
		return nil, err
	}
	points := make([]RestorePoint, 0, len(files))
	for index := len(files) - 1; index >= 0; index-- {
		points = append(points, describeRestorePoint(files[index]))
	}
	return points, nil
}

// describeRestorePoint 读出恢复点的渠道数;读或解析失败时只标不可恢复,不影响列出其他恢复点。
func describeRestorePoint(file restorePointFile) RestorePoint {
	point := RestorePoint{
		ID:        file.id,
		CreatedAt: time.Unix(0, file.stamp),
	}
	data, err := os.ReadFile(file.path)
	if err != nil {
		return point
	}
	if _, cfg, decodeErr := decodeConfig(data); decodeErr == nil {
		point.Loadable = true
		point.ProviderCount = len(cfg.Providers)
	}
	return point
}

// ReadRestorePoint 读出恢复点里的配置(已归一化),不写任何文件。
// 过不了 NormalizeConfig(例如来自更新的版本)时返回错误,调用方据此拒绝恢复。
func (store *Store) ReadRestorePoint(id string) (Config, error) {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return Config{}, errors.New("配置存储未初始化")
	}
	if _, valid := parseRestorePointID(id); !valid {
		return Config{}, errRestorePointNotFound
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	path := store.restorePointPath(id)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return Config{}, errRestorePointNotFound
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("读取恢复点失败: %w", err)
	}
	_, cfg, err := decodeConfig(data)
	if err != nil {
		return Config{}, fmt.Errorf("这个恢复点无法加载(可能来自更新版本的 VibeOne),未做任何改动: %w", err)
	}
	return cfg, nil
}
