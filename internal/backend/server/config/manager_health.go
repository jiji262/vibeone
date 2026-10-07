package config

import (
	"errors"
	"log"
)

// ConfigHealth 描述磁盘上的 config.yaml 当前能否加载。
// Degraded 时内存里跑的是上次有效配置(启动期为默认配置),原文件保持不动。
type ConfigHealth struct {
	Degraded   bool   `json:"degraded"`
	Error      string `json:"error,omitempty"`
	BackupPath string `json:"backupPath,omitempty"`
}

// Health 返回 config.yaml 当前的加载状态副本。
func (manager *Manager) Health() ConfigHealth {
	if manager == nil {
		return ConfigHealth{}
	}
	manager.reloadMu.Lock()
	defer manager.reloadMu.Unlock()
	return manager.health
}

// updateCurrentIfDegraded 在降级态下只改内存配置,返回是否已处理。判断、读取与写入都在 reloadMu 下完成:
// 否则两步之间成功的热重载会被调用方手里的旧快照覆盖。mutate 持锁执行,不得回调 Manager 的方法。
func (manager *Manager) updateCurrentIfDegraded(mutate func(*Config)) bool {
	manager.reloadMu.Lock()
	defer manager.reloadMu.Unlock()
	if !manager.health.Degraded {
		return false
	}
	next := manager.currentConfig()
	mutate(&next)
	manager.setCurrent(next)
	return true
}

// archiveBeforeOverwrite 在降级态下的显式保存前,确保磁盘上无法加载的原文已有副本。
func (manager *Manager) archiveBeforeOverwrite() {
	if !manager.Health().Degraded {
		return
	}
	if _, err := manager.store.ArchiveIfUnloadable(); err != nil {
		log.Printf("config archive before save failed path=%s error=%v", manager.store.Path(), err)
	}
}

// isKnownFailureLocked 判断文件是否仍是上次无法加载的那一份,避免每个周期重复读盘。
func (manager *Manager) isKnownFailureLocked(next fileSnapshot) bool {
	return manager.health.Degraded && next == manager.failedSnapshot
}

// recordReloadFailureLocked 记录热重载失败:保留内存中的上次有效配置,日志按错误文本去重。
func (manager *Manager) recordReloadFailureLocked(next fileSnapshot, err error) {
	errText := err.Error()
	if errText != manager.reloadError {
		log.Printf("config hot reload skipped path=%s error=%v", manager.store.Path(), err)
		manager.reloadError = errText
	}
	var corrupt *CorruptConfigError
	if errors.As(err, &corrupt) {
		manager.markDegradedLocked(next, corrupt)
	}
}

// markDegradedLocked 进入降级态;Error 只放失败原因,沿用配置等说明交给界面文案。
func (manager *Manager) markDegradedLocked(failed fileSnapshot, corrupt *CorruptConfigError) {
	reason := corrupt.Error()
	if corrupt.Err != nil {
		reason = corrupt.Err.Error()
	}
	manager.failedSnapshot = failed
	manager.health = ConfigHealth{Degraded: true, Error: reason, BackupPath: corrupt.BackupPath}
}

func (manager *Manager) clearDegradedLocked() {
	manager.health = ConfigHealth{}
	manager.failedSnapshot = fileSnapshot{}
}
