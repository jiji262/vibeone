package clients

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	serverconfig "cursor/internal/backend/server/config"
)

// manifestMu 串行化 manifest.json 的「读→改→整体写回」临界区。
// CaptureOriginal/Restore 可能对不同 clientID 并发调用(如启动时自动接管
// claude-code 与 codex 两个客户端),若不加锁,后写入的一方会用自己内存里
// 不含对方新条目的 manifest 整体覆盖磁盘,导致先完成的条目被静默丢失。
var manifestMu sync.Mutex

// manifestFileState 记录捕获时某文件是否存在。existed=false 是有意义的状态:
// 恢复时据此删除目标文件(恢复成「不存在」),而不是跳过不处理。
type manifestFileState struct {
	Existed bool `json:"existed"`
}

type manifestClientState struct {
	// CapturedAt 是捕获时刻的毫秒时间戳。
	CapturedAt int64                        `json:"capturedAt"`
	Files      map[string]manifestFileState `json:"files"`
	// ClaudeBaseURLs 是本会话接管写进 ANTHROPIC_BASE_URL 的非回环地址(中继监听在 0.0.0.0、
	// 局域网 IP 等时),恢复与陈旧判定据此认出它是我方值。可选字段,旧版本忽略;回环地址由
	// 通用判据认出、不记,默认配置下条目格式与旧版一致。
	ClaudeBaseURLs []string `json:"claudeBaseURLs,omitempty"`
	// CodexOwned 是本会话为接管从 config.toml 移走或改写掉的用户原字节(见 codexOwnedState)。
	// 可选字段,旧版本忽略并整份恢复;本版本建的 Codex 条目带它,接管按定向合并写入。
	CodexOwned *codexOwnedState `json:"codexOwned,omitempty"`
}

type snapshotManifest struct {
	Version int                            `json:"version"`
	Clients map[string]manifestClientState `json:"clients"`
}

func loadManifest() (snapshotManifest, error) {
	manifest := snapshotManifest{Version: 1, Clients: map[string]manifestClientState{}}
	data, err := readFileNoFollow(manifestPath())
	if errors.Is(err, os.ErrNotExist) {
		return manifest, nil
	}
	if err != nil {
		return snapshotManifest{}, fmt.Errorf("读取快照清单失败: %w", err)
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		// 保护性拒绝:自动重建会丢掉 existed=false 语义,导致恢复时误删/漏删。
		// 错误信息必须给出手工出路,这是用户唯一的自救路径。
		return snapshotManifest{}, fmt.Errorf(
			"快照清单 %s 已损坏,拒绝继续以防覆盖原始快照;请从备份目录 %s 手工取回配置,删除损坏的清单后重新接管: %w",
			manifestPath(), backupsDirPath(), err)
	}
	if manifest.Clients == nil {
		manifest.Clients = map[string]manifestClientState{}
	}
	return manifest, nil
}

func saveManifest(manifest snapshotManifest) error {
	encoded, err := encodeJSONFile(manifest)
	if err != nil {
		return err
	}
	return atomicWrite(manifestPath(), encoded)
}

// CaptureOriginal 捕获客户端本次接管前的快照。已有条目时保留不动(接管期间反复 Apply
// 不覆盖基线);只有 live 已确认不含我方任何值(LiveFreeOfTakeover),条目才算上一会话
// 遗留的陈旧条目并重拍,覆盖前旧快照先挪进归档。live 含我方值(崩溃残留、别名残留)时
// 先按字段清洗再入快照,避免把 localhost 占位配置存成恢复基线
// (对齐外部配置管理工具启动顺序陷阱的解法)。
func CaptureOriginal(clientID string) error {
	return captureOriginal(clientID, "")
}

// captureOriginal 同 CaptureOriginal。claudeBaseURL 是随后要写入的 ANTHROPIC_BASE_URL(Codex 为空):
// 它与条目已记下的地址一起算作我方值,非回环时记进条目。
func captureOriginal(clientID string, claudeBaseURL string) error {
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
	if entry, exists := manifest.Clients[clientID]; exists {
		owner := claudeOwnership{writtenBaseURLs: append(slices.Clone(entry.ClaudeBaseURLs), claudeBaseURL)}
		if !liveFreeOfTakeover(clientID, owner) {
			return recordClaudeBaseURL(manifest, clientID, claudeBaseURL)
		}
	}
	residue := liveIsManaged(clientID)
	recorded, _ := rememberClaudeBaseURL(nil, claudeBaseURL)
	entry := manifestClientState{CapturedAt: time.Now().UnixMilli(), Files: map[string]manifestFileState{},
		ClaudeBaseURLs: recorded}
	if clientID == serverconfig.ClientCodex {
		entry.CodexOwned = &codexOwnedState{}
	}
	for _, file := range files {
		path, pathErr := file.path()
		if pathErr != nil {
			return pathErr
		}
		existed, captureErr := captureFile(file, path, residue)
		if captureErr != nil {
			return captureErr
		}
		entry.Files[file.snapshotName] = manifestFileState{Existed: existed}
	}
	manifest.Clients[clientID] = entry
	return saveManifest(manifest)
}

// captureFile 原样字节拷贝进快照目录(不经任何解析/重序列化);含我方值时先清洗。
// Codex auth 快照必须整份保留(Global Constraints 甲):tokens/last_refresh/auth_mode
// 等字段一律不裁剪,internal/codexauth 依赖它们作为凭据来源。
// 已有的旧快照文件一律先挪进归档再覆盖或清掉,只挪不删。
func captureFile(file managedFile, path string, residue bool) (bool, error) {
	data, err := readFileNoFollow(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, retireSnapshot(file.snapshotName)
	}
	if err != nil {
		return false, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	data = sanitizeCapturedSnapshot(file.snapshotName, data, residue)
	if err := archiveSnapshotBeforeOverwrite(file.snapshotName, data); err != nil {
		return false, err
	}
	if err := atomicWrite(snapshotFilePath(file.snapshotName), data); err != nil {
		return false, err
	}
	return true, nil
}

// SnapshotInfo 返回客户端快照是否已捕获及捕获时间(毫秒)。
func SnapshotInfo(clientID string) (bool, int64, error) {
	manifest, err := loadManifest()
	if err != nil {
		return false, 0, err
	}
	entry, exists := manifest.Clients[clientID]
	if !exists {
		return false, 0, nil
	}
	return true, entry.CapturedAt, nil
}

// Restore 把客户端恢复到原始快照,按默认策略(保留外部修改)。见 RestoreWithPolicy。
func Restore(clientID string) error {
	_, err := RestoreWithPolicy(clientID, RestoreKeepExternal)
	return err
}

// RestoreWithPolicy 把客户端恢复到原始快照并返回摘要。Claude 按字段恢复(只还原我方写入的键);
// Codex 的 auth.json 整份替换,config.toml 在合并模式的会话里按字段恢复(见 restoreCodexConfig)。
// policy 只决定接管期间被外部改过的受管项是保留还是换回快照值。
// 写前无条件备份当前 live(不受任何开关控制,对齐外部配置管理工具的恢复前备份语义)。
func RestoreWithPolicy(clientID string, policy RestorePolicy) (RestoreSummary, error) {
	files := clientFiles(clientID)
	if files == nil {
		return RestoreSummary{}, fmt.Errorf("未知客户端 %s", clientID)
	}
	manifest, err := loadManifest()
	if err != nil {
		return RestoreSummary{}, err
	}
	entry, exists := manifest.Clients[clientID]
	if !exists {
		return RestoreSummary{}, fmt.Errorf("客户端 %s 尚未保存原始快照", clientID)
	}
	var backups []string
	for _, file := range files {
		if path, pathErr := file.path(); pathErr == nil {
			if backup := backupFile(path, file.tag); backup != "" {
				backups = append(backups, backup)
			}
		}
	}
	var summary RestoreSummary
	if clientID == serverconfig.ClientCodex {
		summary, err = restoreCodex(files, entry, policy)
	} else {
		summary, err = restoreClaudeWithPolicy(files[0], entry, policy)
		logClaudeRestoreConflicts(summary.KeptExternalKeys)
	}
	if err != nil {
		return RestoreSummary{}, err
	}
	summary.BackupFiles = backups
	return summary, nil
}

func restoreFile(file managedFile, entry manifestClientState) error {
	path, err := file.path()
	if err != nil {
		return err
	}
	state := entry.Files[file.snapshotName]
	if !state.Existed {
		if err := removeFileNoFollow(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除 %s 失败: %w", path, err)
		}
		return nil
	}
	data, err := readFileNoFollow(filepath.Join(originalDirPath(), file.snapshotName))
	if err != nil {
		return fmt.Errorf("读取快照 %s 失败: %w", file.snapshotName, err)
	}
	return atomicWrite(path, data)
}

// restoreCodex 先 auth 后 config;config 失败时把 auth 回滚到「本次调用开始时」
// 的字节(不是原始快照)——保证两个文件要么都变、要么都不变。
func restoreCodex(files []managedFile, entry manifestClientState, policy RestorePolicy) (RestoreSummary, error) {
	authPath, err := files[0].path()
	if err != nil {
		return RestoreSummary{}, err
	}
	oldAuth, readErr := readFileNoFollow(authPath)
	authExisted := readErr == nil
	if err := restoreFile(files[0], entry); err != nil {
		return RestoreSummary{}, err
	}
	summary, err := restoreCodexConfig(files[1], entry, policy)
	if err != nil {
		if rollbackErr := rollbackFile(authPath, oldAuth, authExisted); rollbackErr != nil {
			return RestoreSummary{}, fmt.Errorf("恢复 config.toml 失败,auth.json 回滚亦失败,请从 %s 或 %s 手工恢复: %w; 回滚错误: %v",
				originalDirPath(), backupsDirPath(), err, rollbackErr)
		}
		return RestoreSummary{}, fmt.Errorf("恢复 config.toml 失败,auth.json 已回滚: %w", err)
	}
	logCodexRestoreConflicts(summary.KeptExternalKeys)
	return summary, nil
}

// rollbackFile 把文件回滚到给定原始字节(不经 JSON 重序列化,逐字节精确);
// 原来不存在则删除刚写的新文件。回滚本身也可能失败(如磁盘满,往往与触发
// 回滚的原始写入失败同源),调用方必须据实际结果拼接错误文案,不能无条件
// 断言回滚成功(finding #2)。
func rollbackFile(path string, previous []byte, existed bool) error {
	if existed {
		return atomicWrite(path, previous)
	}
	if err := removeFileNoFollow(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
