package clients

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// CaptureOriginal 捕获客户端原始快照。幂等:manifest 里已有该客户端条目就直接返回,
// 永不覆盖——快照就是「用户原始状态」的定义。若 live 当前是本应用占位残留
// (崩溃遗留),先清洗再入快照,避免把 localhost 占位配置存成恢复基线
// (对齐外部配置管理工具启动顺序陷阱的解法)。
func CaptureOriginal(clientID string) error {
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
	if _, exists := manifest.Clients[clientID]; exists {
		return nil
	}
	residue := liveIsManaged(clientID)
	entry := manifestClientState{CapturedAt: time.Now().UnixMilli(), Files: map[string]manifestFileState{}}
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

// captureFile 原样字节拷贝进快照目录(不经任何解析/重序列化);残留态下先清洗。
// Codex auth 快照必须整份保留(Global Constraints 甲):tokens/last_refresh/auth_mode
// 等字段一律不裁剪,internal/codexauth 依赖它们作为凭据来源。
func captureFile(file managedFile, path string, residue bool) (bool, error) {
	data, err := readFileNoFollow(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	if residue {
		data = sanitizeResidueSnapshot(file.snapshotName, data)
	}
	if err := atomicWrite(filepath.Join(originalDirPath(), file.snapshotName), data); err != nil {
		return false, err
	}
	return true, nil
}

// sanitizeResidueSnapshot 把占位残留清洗成可用的恢复基线:
// Claude 剥掉 8 个受管 env 键(其余原样保留);Codex auth 剥掉占位 key
// (OAuth 材料保留);Codex config 整体清空——空 config 即 Codex 官方默认,
// 对齐外部配置管理工具「官方默认基线」的语义。
func sanitizeResidueSnapshot(snapshotName string, data []byte) []byte {
	switch snapshotName {
	case "claude-settings.json":
		return sanitizeCapturedClaude(data)
	case "codex-auth.json":
		return sanitizeCapturedCodexAuth(data)
	case "codex-config.toml":
		return []byte{}
	default:
		return data
	}
}

func sanitizeCapturedClaude(data []byte) []byte {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return data
	}
	object, ok := value.(map[string]any)
	if !ok {
		return data
	}
	if env, ok := object["env"].(map[string]any); ok {
		for _, key := range claudeManagedEnvKeys {
			delete(env, key)
		}
		object["env"] = env
	}
	encoded, err := encodeJSONFile(object)
	if err != nil {
		return data
	}
	return encoded
}

// sanitizeCapturedCodexAuth 只剥除等于占位 key 的 OPENAI_API_KEY。
// 铁律(Global Constraints 甲/乙):除剥除占位 key 外不得触碰任何字段——
// tokens/last_refresh/auth_mode 必须原样保留;该快照文件的唯一权威读取方是
// internal/codexauth,本引擎不解析 JWT、不用 token 发请求。
func sanitizeCapturedCodexAuth(data []byte) []byte {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return data
	}
	object, ok := value.(map[string]any)
	if !ok {
		return data
	}
	if key, _ := object["OPENAI_API_KEY"].(string); key == serverconfig.RelayPlaceholderKey {
		delete(object, "OPENAI_API_KEY")
	}
	encoded, err := encodeJSONFile(object)
	if err != nil {
		return data
	}
	return encoded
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

// Restore 把客户端恢复到原始快照。Claude 按字段恢复(只还原我方写入的键),
// Codex 仍整份替换。写前无条件备份当前 live(不受任何开关控制,对齐外部配置管理工具的恢复前备份语义)。
func Restore(clientID string) error {
	files := clientFiles(clientID)
	if files == nil {
		return fmt.Errorf("未知客户端 %s", clientID)
	}
	manifest, err := loadManifest()
	if err != nil {
		return err
	}
	entry, exists := manifest.Clients[clientID]
	if !exists {
		return fmt.Errorf("客户端 %s 尚未保存原始快照", clientID)
	}
	for _, file := range files {
		if path, pathErr := file.path(); pathErr == nil {
			backupFile(path, file.tag)
		}
	}
	if clientID == serverconfig.ClientCodex {
		return restoreCodex(files, entry)
	}
	conflicts, err := restoreClaude(files[0], entry)
	logClaudeRestoreConflicts(conflicts)
	return err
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
func restoreCodex(files []managedFile, entry manifestClientState) error {
	authPath, err := files[0].path()
	if err != nil {
		return err
	}
	oldAuth, readErr := readFileNoFollow(authPath)
	authExisted := readErr == nil
	if err := restoreFile(files[0], entry); err != nil {
		return err
	}
	if err := restoreFile(files[1], entry); err != nil {
		if rollbackErr := rollbackFile(authPath, oldAuth, authExisted); rollbackErr != nil {
			return fmt.Errorf("恢复 config.toml 失败,auth.json 回滚亦失败,请从 %s 或 %s 手工恢复: %w; 回滚错误: %v",
				originalDirPath(), backupsDirPath(), err, rollbackErr)
		}
		return fmt.Errorf("恢复 config.toml 失败,auth.json 已回滚: %w", err)
	}
	return nil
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
