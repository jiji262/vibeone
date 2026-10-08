package config

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 恢复点:用户显式保存会删掉渠道或改动其凭据时,覆盖前把旧 config.yaml 原样复制成
// config.yaml.bak-<纳秒时间戳>。旧版本不认识这些旁路文件,删掉即回退。
const (
	restorePointInfix = ".bak-"
	// maxRestorePoints 是恢复点的保留上限,超出时删最旧的。
	maxRestorePoints = 10
	// restorePointStampDigits 是纳秒时间戳的位数(2001–2286 年恒为 19 位)。只认这种形态,
	// 清理时不会碰到用户手工留的 config.yaml.bak-20240101 之类的文件。
	restorePointStampDigits = 19
	// restorePointCreateAttempts 是时间戳撞名时顺延重试的次数上限。
	restorePointCreateAttempts = 16
)

// RestorePoint 描述一个配置恢复点。Loadable 为 false 时(例如来自更新版本)不能恢复,ProviderCount 为 0。
type RestorePoint struct {
	ID            string
	CreatedAt     time.Time
	ProviderCount int
	Loadable      bool
}

// restorePointFile 是磁盘上一个可识别的恢复点。
type restorePointFile struct {
	id    string
	path  string
	stamp int64
}

// SaveWithRestorePoint 是用户显式保存:覆盖前若会删掉渠道或改动其凭据,先把旧文件留成恢复点。
// 后台写入走 Save,永远不留。恢复点写不出来只记日志,保存照常进行(与没有这项功能时一致)。
func (store *Store) SaveWithRestorePoint(_ context.Context, cfg Config) (Config, error) {
	return store.save(cfg, true)
}

// keepRestorePointLocked 在写盘前判断并留恢复点;旧文件不存在或读不到时没有可留的东西。
func (store *Store) keepRestorePointLocked(next Config) {
	data, err := os.ReadFile(store.path)
	if err != nil || !overwriteNeedsRestorePoint(data, next) {
		return
	}
	if _, err := store.writeRestorePointLocked(data); err != nil {
		log.Printf("config restore point failed path=%s error=%v", store.path, err)
	}
}

// overwriteNeedsRestorePoint 判断用 next 覆盖 previous 是否具有破坏性。
// 旧文件无法解析时算不出来,一律视为需要。
func overwriteNeedsRestorePoint(previous []byte, next Config) bool {
	_, decoded, err := decodeConfig(previous)
	if err != nil {
		return true
	}
	remaining := make(map[string]ProviderConfig, len(next.Providers))
	for _, provider := range next.Providers {
		remaining[provider.ID] = provider
	}
	for _, before := range decoded.Providers {
		after, kept := remaining[before.ID]
		if !kept || providerCredentialsChanged(before, after) {
			return true
		}
	}
	return false
}

// providerCredentialsChanged 判断渠道的连接凭据是否变了;自定义请求头的取值同样可能是凭据。
func providerCredentialsChanged(before, after ProviderConfig) bool {
	return before.APIKey != after.APIKey ||
		before.BaseURL != after.BaseURL ||
		before.CredentialSource != after.CredentialSource ||
		before.CustomHeadersJSON != after.CustomHeadersJSON
}

// CreateRestorePoint 无条件把当前 config.yaml 留成恢复点(从恢复点恢复前调用),返回恢复点路径;
// 文件不存在时返回空串。
func (store *Store) CreateRestorePoint() (string, error) {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return "", errors.New("配置存储未初始化")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	data, err := os.ReadFile(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取用户配置失败: %w", err)
	}
	return store.writeRestorePointLocked(data)
}

// writeRestorePointLocked 写一份恢复点并按上限清理;已有同样内容的恢复点时直接复用。
func (store *Store) writeRestorePointLocked(data []byte) (string, error) {
	existing, err := store.restorePointFilesLocked()
	if err != nil {
		return "", err
	}
	for _, point := range existing {
		if saved, readErr := os.ReadFile(point.path); readErr == nil && bytes.Equal(saved, data) {
			return point.path, nil
		}
	}
	path, err := store.createRestorePointFileLocked(data)
	if err != nil {
		return "", err
	}
	store.pruneRestorePointsLocked()
	return path, nil
}

// createRestorePointFileLocked 以当前纳秒时间戳独占创建恢复点文件;撞名时顺延,绝不覆盖已有文件。
func (store *Store) createRestorePointFileLocked(data []byte) (string, error) {
	stamp := time.Now().UnixNano()
	for range restorePointCreateAttempts {
		path := store.restorePointPath(strconv.FormatInt(stamp, 10))
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, configFileMode)
		if errors.Is(err, fs.ErrExist) {
			stamp++
			continue
		}
		if err != nil {
			return "", fmt.Errorf("创建恢复点失败: %w", err)
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			_ = os.Remove(path)
			return "", fmt.Errorf("写入恢复点失败: %w", err)
		}
		return path, nil
	}
	return "", errors.New("创建恢复点失败: 文件名冲突")
}

// pruneRestorePointsLocked 只保留最新的 maxRestorePoints 份;删除失败只记日志。
func (store *Store) pruneRestorePointsLocked() {
	points, err := store.restorePointFilesLocked()
	if err != nil || len(points) <= maxRestorePoints {
		return
	}
	for _, point := range points[:len(points)-maxRestorePoints] {
		if err := os.Remove(point.path); err != nil {
			log.Printf("config restore point prune failed path=%s error=%v", point.path, err)
		}
	}
}

// restorePointFilesLocked 列出可识别的恢复点(只认普通文件),按时间从旧到新。
func (store *Store) restorePointFilesLocked() ([]restorePointFile, error) {
	entries, err := os.ReadDir(filepath.Dir(store.path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取恢复点目录失败: %w", err)
	}
	prefix := filepath.Base(store.path) + restorePointInfix
	points := make([]restorePointFile, 0, maxRestorePoints)
	for _, entry := range entries {
		id, found := strings.CutPrefix(entry.Name(), prefix)
		stamp, valid := parseRestorePointID(id)
		if !found || !valid || !entry.Type().IsRegular() {
			continue
		}
		points = append(points, restorePointFile{id: id, path: store.restorePointPath(id), stamp: stamp})
	}
	slices.SortFunc(points, func(left, right restorePointFile) int { return cmp.Compare(left.stamp, right.stamp) })
	return points, nil
}

// parseRestorePointID 只接受 19 位十进制数字,返回其纳秒时间戳。
func parseRestorePointID(id string) (int64, bool) {
	if len(id) != restorePointStampDigits {
		return 0, false
	}
	for _, digit := range id {
		if digit < '0' || digit > '9' {
			return 0, false
		}
	}
	stamp, err := strconv.ParseInt(id, 10, 64)
	return stamp, err == nil
}

func (store *Store) restorePointPath(id string) string {
	return store.path + restorePointInfix + id
}
