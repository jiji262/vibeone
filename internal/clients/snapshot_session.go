package clients

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// claudeBaseURLHistoryLimit 是条目最多记下的写入地址数。live 每次 Apply 都被重写成最新地址,
// 只有最近一两次可能还留在 live 里(记下后写入失败);上限只防端口 0 一类场景下无限增长。
const claudeBaseURLHistoryLimit = 4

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
	return removeSnapshotFiles(files)
}

// removeSnapshotFiles 删掉客户端的快照文件(不存在不算错),调用方已先删掉 manifest 条目。
func removeSnapshotFiles(files []managedFile) error {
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
// 无从找回,用户自己的回环 /claude 地址不能被当成残留;Codex 同理只剥占位 key 与模板写入的值
// (见 restoreCodexWithoutSnapshot)。若仍报「尚未保存原始快照」,全部还原会每次失败、启动残留每次重报。
// relayBaseURL 是当前中继根地址:非回环中继写入的 BASE_URL 没有条目可查,只能按它精确比对。
func RestoreWithoutSnapshot(clientID string, relayBaseURL string) error {
	if clientID == serverconfig.ClientCodex {
		return restoreCodexWithoutSnapshot()
	}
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
	owner := claudeOwnership{writtenBaseURLs: []string{claudeBaseURLForRelay(relayBaseURL)}}
	merged, _ := owner.merge(live, map[string]any{})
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

// archiveSnapshot 把旧快照写进归档,并在 app.log 记下归档文件的位置(不记内容)——
// 它可能是用户原始配置仅存的一份,排障时要能找到。
func archiveSnapshot(snapshotName string, data []byte) error {
	name := fmt.Sprintf("%s%s-%d", snapshotArchivePrefix, snapshotName, time.Now().UnixNano())
	archivePath := filepath.Join(backupsDirPath(), name)
	if err := atomicWrite(archivePath, data); err != nil {
		return fmt.Errorf("归档旧快照 %s 失败,拒绝覆盖: %w", snapshotName, err)
	}
	logger.Infof("接管快照被替换,旧快照已归档 path=%s", archivePath)
	pruneClientBackups(backupsDirPath(), archiveBackupGroup(snapshotName))
	return nil
}

// rememberClaudeBaseURL 把本次要写入的非回环地址追加进记录;空串、回环地址与已记过的不记。
func rememberClaudeBaseURL(recorded []string, written string) ([]string, bool) {
	if written == "" || isOurClaudeBaseURL(written) || slices.Contains(recorded, written) {
		return recorded, false
	}
	updated := append(slices.Clone(recorded), written)
	if len(updated) > claudeBaseURLHistoryLimit {
		updated = updated[len(updated)-claudeBaseURLHistoryLimit:]
	}
	return updated, true
}

// recordClaudeBaseURL 在保留已有条目时补记本次要写入的地址(会话内中继地址可能变:未启动时按配置
// 推算、启动后按实际监听地址);没有新地址不写 manifest。调用方持有 manifestMu。
func recordClaudeBaseURL(manifest snapshotManifest, clientID string, written string) error {
	entry := manifest.Clients[clientID]
	updated, changed := rememberClaudeBaseURL(entry.ClaudeBaseURLs, written)
	if !changed {
		return nil
	}
	entry.ClaudeBaseURLs = updated
	manifest.Clients[clientID] = entry
	return saveManifest(manifest)
}
