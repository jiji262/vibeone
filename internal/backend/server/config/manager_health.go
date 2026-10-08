package config

import (
	"context"
	"errors"
	"fmt"
	"log"
)

// ConfigHealth 描述磁盘上的 config.yaml 当前能否加载。
// Degraded 时内存里跑的是上次有效配置(启动期为默认配置),原文件保持不动。
type ConfigHealth struct {
	Degraded   bool   `json:"degraded"`
	Error      string `json:"error,omitempty"`
	BackupPath string `json:"backupPath,omitempty"`
	// ArchivedPath 是显式保存覆盖无法加载的原文前留下的副本路径,保留到进程重启。
	ArchivedPath string `json:"archivedPath,omitempty"`
}

// Health 返回 config.yaml 当前的加载状态副本。
// 降级态下先探测一次文件(有节流,通常只是一次 stat):用户修好文件后,横幅不必等别的读配置调用才消失。
func (manager *Manager) Health() ConfigHealth {
	if manager == nil {
		return ConfigHealth{}
	}
	if manager.degraded() {
		manager.reloadIfChanged(context.Background())
	}
	manager.reloadMu.Lock()
	defer manager.reloadMu.Unlock()
	return manager.health
}

func (manager *Manager) degraded() bool {
	manager.reloadMu.Lock()
	defer manager.reloadMu.Unlock()
	return manager.health.Degraded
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

// archiveBeforeOverwrite 在显式保存前调用:磁盘上的原文无法加载时先留副本,返回副本路径(无需留档时为空)。
// 不只看降级态:节流窗口内刚被写坏、热重载还没发现的文件同样要留。保存是低频操作,好文件只多一次读与解析。
// 副本写不出来时返回错误,调用方据此放弃保存:否则原文会在没有任何备份的情况下被覆盖。
func (manager *Manager) archiveBeforeOverwrite() (string, error) {
	archived, err := manager.store.ArchiveIfUnloadable()
	if err != nil {
		log.Printf("config archive before save failed path=%s error=%v", manager.store.Path(), err)
		return "", fmt.Errorf("配置文件无法加载且没能另存副本,已取消保存以免覆盖原文件: %w", err)
	}
	return archived, nil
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
	manager.health = ConfigHealth{
		Degraded:     true,
		Error:        reason,
		BackupPath:   corrupt.BackupPath,
		ArchivedPath: manager.health.ArchivedPath,
	}
}

// clearDegradedLocked 清除降级态;ArchivedPath 保留到进程重启。
func (manager *Manager) clearDegradedLocked() {
	manager.health = ConfigHealth{ArchivedPath: manager.health.ArchivedPath}
	manager.failedSnapshot = fileSnapshot{}
}
