// 本文件提供 CLI/桌面客户端配置文件的 JSON 事务基础设施。
// 铁律:增量读改写绝不整体覆盖;写前快照+备份,失败整体回滚;
// live 文件非法 JSON 时按各文件的策略拒写或兜底,绝不静默毁坏用户配置。
package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	serverconfig "cursor/internal/backend/server/config"
)

// readJSONObjectLenient 读 JSON 对象;不存在/非对象时兜底空对象。
// 用于 Claude 桌面 App 配置(容错优先,对齐外部配置管理工具的宽松策略)。
func readJSONObjectLenient(path string) map[string]any {
	data, err := readFileNoFollow(path)
	if err != nil {
		return map[string]any{}
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil || payload == nil {
		return map[string]any{}
	}
	return payload
}

// readJSONObjectStrict 读 JSON 对象;文件存在但不是合法对象时报错拒写,
// 绝不覆盖疑似损坏或手改的 Claude Code 自身配置(严格策略,r2 §5.4)。
// 第二个返回值表示文件是否存在。
func readJSONObjectStrict(path string) (map[string]any, bool, error) {
	data, err := readFileNoFollow(path)
	if os.IsNotExist(err) {
		return map[string]any{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil || payload == nil {
		return nil, true, fmt.Errorf("文件 %s 不是合法 JSON 对象,拒绝覆盖", path)
	}
	return payload, true, nil
}

// writeJSONObjectAtomic 统一 JSON 对象落盘:编码走 Plan 2 的 encodeJSONFile
// (两空格缩进、不转义 HTML、末尾换行、键字母序),写入走 Plan 2 的 atomicWrite
// (同包,含建父目录与临时文件+rename 原子替换)。禁止重复实现原子写。
func writeJSONObjectAtomic(path string, payload map[string]any) error {
	data, err := encodeJSONFile(payload)
	if err != nil {
		return err
	}
	return atomicWrite(path, data)
}

// fileSnapshot 记录单个文件的原始字节;content 为 nil 表示原本不存在。
type fileSnapshot struct {
	path    string
	content []byte
}

func snapshotFiles(paths []string) ([]fileSnapshot, error) {
	snapshots := make([]fileSnapshot, 0, len(paths))
	for _, path := range paths {
		data, err := readFileNoFollow(path)
		if os.IsNotExist(err) {
			snapshots = append(snapshots, fileSnapshot{path: path})
			continue
		}
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, fileSnapshot{path: path, content: data})
	}
	return snapshots, nil
}

// backupSnapshots 把已存在的文件备份到 backupDir(时间戳+序号+原名),每组(序号+原名)
// 只保留最近若干份;备份失败即中止——没有备份就不允许动用户文件(清理失败不中止)。生产调用一律传接管引擎的
// backupsDirPath()(usage/clients/backups),与 Plan 2
// 的 backupFile 共用同一个备份目录,绝不另设第二套;此处不复用尽力而为的
// backupFile 本体,因为伪事务需要「多文件成组 + 失败中止」语义。
func backupSnapshots(snapshots []fileSnapshot, backupDir string) error {
	stamp := time.Now().Format("20060102-150405.000")
	for index, snapshot := range snapshots {
		if snapshot.content == nil {
			continue
		}
		name := fmt.Sprintf("%s-%d-%s", stamp, index, filepath.Base(snapshot.path))
		if err := atomicWrite(filepath.Join(backupDir, name), snapshot.content); err != nil {
			return err
		}
		pruneClientBackups(backupDir, snapshotBackupGroup(index, filepath.Base(snapshot.path)))
	}
	return nil
}

func restoreSnapshots(snapshots []fileSnapshot) error {
	var finalErr error
	for _, snapshot := range snapshots {
		if snapshot.content == nil {
			if err := removeFileNoFollow(snapshot.path); err != nil && !os.IsNotExist(err) {
				finalErr = errors.Join(finalErr, err)
			}
			continue
		}
		if err := atomicWrite(snapshot.path, snapshot.content); err != nil {
			finalErr = errors.Join(finalErr, err)
		}
	}
	return finalErr
}

// withRollback 把多文件写入包成伪事务:快照→备份→执行→失败按快照整体回滚,
// 杜绝「根配置已改而 profile 写失败」的半写状态(r2 §1.7)。
func withRollback(paths []string, backupDir string, op func() error) error {
	snapshots, err := snapshotFiles(paths)
	if err != nil {
		return fmt.Errorf("读取写前快照失败: %w", err)
	}
	if err := backupSnapshots(snapshots, backupDir); err != nil {
		return fmt.Errorf("写前备份失败: %w", err)
	}
	if err := op(); err != nil {
		if rollbackErr := restoreSnapshots(snapshots); rollbackErr != nil {
			return fmt.Errorf("%w;回滚失败: %v", err, rollbackErr)
		}
		return err
	}
	return nil
}

// PrepareOverlaySidecarRollback captures files outside the composed config.
// The overlay manager restores the config itself; this closure restores sidecars.
func PrepareOverlaySidecarRollback(clientID string) (func() error, error) {
	var files []managedFile
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return func() error { return nil }, nil
	case serverconfig.ClientCodex:
		files = clientFiles(clientID)[:1]
	default:
		return nil, fmt.Errorf("未知客户端 %s", clientID)
	}
	paths := make([]string, 0, len(files))
	for _, file := range files {
		path, err := file.path()
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	snapshots, err := snapshotFiles(paths)
	if err != nil {
		return nil, err
	}
	return func() error { return restoreSnapshots(snapshots) }, nil
}

func fileExists(path string) bool {
	return regularFileExistsNoFollow(path)
}

// jsonObjectEquals 语义比较两个 JSON 对象:encoding/json 序列化时对 map 键
// 排序,结果确定,逐字节比对即语义等价。用于写盘前的幂等短路判断。
func jsonObjectEquals(a map[string]any, b map[string]any) bool {
	left, errA := json.Marshal(a)
	right, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(left, right)
}
