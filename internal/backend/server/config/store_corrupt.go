package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// preserveUnloadableLocked 处理无法加载的配置:另存一份内容去重的副本,但不改原文件、不写默认值。
// 原文件保持原样,用户修正后热重载即可生效;副本只是保险,防止之后的显式保存覆盖掉用户唯一的一份配置。
func (store *Store) preserveUnloadableLocked(data []byte, cause error) (Config, error) {
	backupPath, err := store.writeCorruptCopyLocked(data)
	if err != nil {
		backupPath = ""
	}
	return DefaultConfig(), &CorruptConfigError{BackupPath: backupPath, Err: cause}
}

// writeCorruptCopyLocked 写一份 .corrupt-<纳秒> 副本;已有相同内容的副本时直接复用,
// 因为 Store.Load 会被高频调用,不去重就会无限堆积文件。
func (store *Store) writeCorruptCopyLocked(data []byte) (string, error) {
	existing, _ := filepath.Glob(store.path + ".corrupt-*")
	for _, candidate := range existing {
		if saved, err := os.ReadFile(candidate); err == nil && bytes.Equal(saved, data) {
			return candidate, nil
		}
	}
	backupPath := fmt.Sprintf("%s.corrupt-%d", store.path, time.Now().UnixNano())
	if err := os.WriteFile(backupPath, data, configFileMode); err != nil {
		return "", fmt.Errorf("另存无法加载的配置失败: %w", err)
	}
	return backupPath, nil
}

// ArchiveIfUnloadable 在显式保存覆盖磁盘之前调用:磁盘上的原文无法加载时,先确保它有一份副本。
func (store *Store) ArchiveIfUnloadable() (string, error) {
	if store == nil {
		return "", nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	data, cause := store.unloadableContentLocked()
	if cause == nil {
		return "", nil
	}
	return store.writeCorruptCopyLocked(data)
}

// unloadableContentLocked 读磁盘原文:无法加载时返回原文与原因;文件读不到或能加载时原因为 nil(没有要保护的原文)。
func (store *Store) unloadableContentLocked() ([]byte, error) {
	data, err := os.ReadFile(store.path)
	if err != nil {
		return nil, nil
	}
	if _, _, decodeErr := decodeConfig(data); decodeErr != nil {
		return data, decodeErr
	}
	return nil, nil
}
