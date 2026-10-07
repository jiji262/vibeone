package clients

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	serverconfig "cursor/internal/backend/server/config"
)

// snapshotArchivePrefix 是被挪走的旧快照在备份目录里的文件名前缀。
// 它刻意不匹配任何备份清理规则,只受归档自己的上限约束。
const snapshotArchivePrefix = "snapshot-archive-"

func snapshotFilePath(snapshotName string) string {
	return filepath.Join(originalDirPath(), snapshotName)
}

// ForgetSnapshot 在恢复成功后丢弃该客户端本次会话的快照,让下次接管重新捕获。
// 先删 manifest 条目再删快照文件:任何时刻「有条目」都意味着快照文件仍在,
// 删文件失败只会留下无主文件,下次捕获时被挪进归档。
func ForgetSnapshot(clientID string) error {
	files := clientFiles(clientID)
	if files == nil {
		return fmt.Errorf("未知客户端 %s", clientID)
	}
	manifestMu.Lock()
	defer manifestMu.Unlock()
	manifest, err := loadManifest()
	if err != nil {
		return err
	}
	if _, exists := manifest.Clients[clientID]; !exists {
		return nil
	}
	delete(manifest.Clients, clientID)
	if err := saveManifest(manifest); err != nil {
		return err
	}
	var finalErr error
	for _, file := range files {
		if err := removeFileNoFollow(snapshotFilePath(file.snapshotName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			finalErr = errors.Join(finalErr, fmt.Errorf("删除快照 %s 失败: %w", file.snapshotName, err))
		}
	}
	return finalErr
}

// RestoreWithoutSnapshot 处理「没有快照条目、live 却可能仍有接管残留」:Claude 只在有接管证据
// (占位 key、vibeone- 别名)时剥掉我方值,没有证据即 no-op、不写备份——没有基线,剥错了原值
// 无从找回,用户自己的回环 /claude 地址不能被当成残留;Codex 维持「尚未保存原始快照」的错误。
func RestoreWithoutSnapshot(clientID string) error {
	if clientID != serverconfig.ClientClaudeCode {
		return Restore(clientID)
	}
	path, err := claudeSettingsPath()
	if err != nil {
		return err
	}
	live, ok := readClaudeLiveObject(path)
	if !ok {
		return fmt.Errorf("%s 不是合法 JSON 对象,且没有原始快照可恢复,已中止以防覆盖", path)
	}
	if !claudeHasTakeoverEvidence(live) {
		return nil
	}
	backupFile(path, "claude-settings")
	merged, _ := mergeClaudeRestore(live, map[string]any{})
	return writeClaudeRestored(path, merged, true)
}

// archiveSnapshotBeforeOverwrite 在用 next 覆盖已有快照前把旧内容挪进归档;内容相同无需归档。
// 读不到旧快照或归档失败都拒绝覆盖——它可能是用户唯一一份干净基线。
func archiveSnapshotBeforeOverwrite(snapshotName string, next []byte) error {
	current, exists, err := readExistingSnapshot(snapshotName)
	if err != nil || !exists || bytes.Equal(current, next) {
		return err
	}
	return archiveSnapshot(snapshotName, current)
}

// retireSnapshot 用于本次捕获时文件不存在(existed=false):旧快照文件挪进归档后移除,
// 防止 internal/codexauth 读到与清单不一致的过期凭据。
func retireSnapshot(snapshotName string) error {
	current, exists, err := readExistingSnapshot(snapshotName)
	if err != nil || !exists {
		return err
	}
	if err := archiveSnapshot(snapshotName, current); err != nil {
		return err
	}
	if err := removeFileNoFollow(snapshotFilePath(snapshotName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("移除旧快照 %s 失败: %w", snapshotName, err)
	}
	return nil
}

func readExistingSnapshot(snapshotName string) ([]byte, bool, error) {
	data, err := readFileNoFollow(snapshotFilePath(snapshotName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("读取旧快照 %s 失败,拒绝覆盖: %w", snapshotName, err)
	}
	return data, true, nil
}

func archiveSnapshot(snapshotName string, data []byte) error {
	name := fmt.Sprintf("%s%s-%d", snapshotArchivePrefix, snapshotName, time.Now().UnixNano())
	if err := atomicWrite(filepath.Join(backupsDirPath(), name), data); err != nil {
		return fmt.Errorf("归档旧快照 %s 失败,拒绝覆盖: %w", snapshotName, err)
	}
	pruneClientBackups(backupsDirPath(), archiveBackupGroup(snapshotName))
	return nil
}
