package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	// configFileMode 是配置文件的固定权限:config.yaml 里躺着全部渠道 API Key 明文,
	// 组/其他用户不得可读。
	configFileMode = os.FileMode(0o600)
	// configDirMode 是配置目录的固定权限,同理 owner-only。
	configDirMode = os.FileMode(0o700)
)

// CorruptConfigError 表示磁盘上的配置无法加载(解析失败或语义校验失败):原文件保持不动,
// 只另存了一份内容去重的副本。调用方据此沿用上次可用的配置,并告诉用户副本在哪儿。
type CorruptConfigError struct {
	BackupPath string
	Err        error
}

func (corrupt *CorruptConfigError) Error() string {
	if corrupt == nil {
		return ""
	}
	if corrupt.BackupPath == "" {
		return fmt.Sprintf("用户配置无法加载,原文件未改动,修正前沿用上次可用的配置: %v", corrupt.Err)
	}
	return fmt.Sprintf("用户配置无法加载,原文件未改动(副本: %s),修正前沿用上次可用的配置: %v", corrupt.BackupPath, corrupt.Err)
}

func (corrupt *CorruptConfigError) Unwrap() error {
	if corrupt == nil {
		return nil
	}
	return corrupt.Err
}

type Store struct {
	path     string
	logsRoot string
	mu       sync.Mutex
}

type fileSnapshot struct {
	exists  bool
	modTime int64
	size    int64
}

func NewStore(path string, logsRoot string) *Store {
	return &Store{
		path:     strings.TrimSpace(path),
		logsRoot: strings.TrimSpace(logsRoot),
	}
}

func (store *Store) Path() string {
	if store == nil {
		return ""
	}
	return store.path
}

func (store *Store) LogsRoot() string {
	if store == nil {
		return ""
	}
	return store.logsRoot
}

func (store *Store) snapshot() fileSnapshot {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return fileSnapshot{}
	}
	info, err := os.Stat(store.path)
	if err != nil {
		return fileSnapshot{}
	}
	return fileSnapshot{
		exists:  true,
		modTime: info.ModTime().UnixNano(),
		size:    info.Size(),
	}
}

// decodeConfig 是「config.yaml 能否加载」的唯一判据:Load 与 ArchiveIfUnloadable 共用。
// 返回解析出的原始配置与归一化结果;原始配置供 Load 判断是否需要写回。
func decodeConfig(data []byte) (Config, Config, error) {
	var raw Config
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return Config{}, Config{}, fmt.Errorf("解析用户配置失败: %w", err)
	}
	normalized, err := NormalizeConfig(raw)
	if err != nil {
		return Config{}, Config{}, err
	}
	return raw, normalized, nil
}

func (store *Store) Load(_ context.Context) (Config, error) {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return DefaultConfig(), nil
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	data, err := os.ReadFile(store.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			defaultConfig := DefaultConfig()
			if err := store.saveLocked(defaultConfig); err != nil {
				return DefaultConfig(), err
			}
			return defaultConfig, nil
		}
		return DefaultConfig(), fmt.Errorf("读取用户配置失败: %w", err)
	}

	store.repairPermissionsLocked()

	current, normalized, err := decodeConfig(data)
	if err != nil {
		return store.preserveUnloadableLocked(data, err)
	}
	if shouldPersistNormalizedConfig(data, current, normalized) {
		if err := store.saveLocked(normalized); err != nil {
			return DefaultConfig(), err
		}
	}
	return normalized, nil
}

// Save 写盘但不留恢复点:供后台写入(如 SaveLastAgentModelHash)使用;用户显式保存走 SaveWithRestorePoint。
// 磁盘原文无法加载时不写盘(写盘只能是用户的显式动作),按 Load 的规则留副本并返回 *CorruptConfigError。
func (store *Store) Save(_ context.Context, cfg Config) (Config, error) {
	return store.save(cfg, false)
}

// save 写盘;explicit 为用户显式保存:按需留恢复点,也可以覆盖无法加载的原文(副本由调用方先留好)。
func (store *Store) save(cfg Config, explicit bool) (Config, error) {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return Config{}, errors.New("配置存储未初始化")
	}

	normalized, err := NormalizeConfig(cfg)
	if err != nil {
		return Config{}, err
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	if explicit {
		store.keepRestorePointLocked(normalized)
	} else if data, cause := store.unloadableContentLocked(); cause != nil {
		// 无法加载的原文多半是用户正在改的文件,后台写入不能拿内存里的旧配置覆盖它。
		return store.preserveUnloadableLocked(data, cause)
	}
	if err := store.saveLocked(normalized); err != nil {
		return Config{}, err
	}
	return normalized, nil
}

func (store *Store) saveLocked(normalized Config) error {
	if err := os.MkdirAll(filepath.Dir(store.path), configDirMode); err != nil {
		return fmt.Errorf("创建用户配置目录失败: %w", err)
	}

	data, err := yaml.Marshal(normalized)
	if err != nil {
		return fmt.Errorf("序列化用户配置失败: %w", err)
	}

	tempPath := store.path + ".tmp"
	if err := os.WriteFile(tempPath, data, configFileMode); err != nil {
		return fmt.Errorf("写入临时配置失败: %w", err)
	}
	if err := os.Rename(tempPath, store.path); err != nil {
		return fmt.Errorf("保存用户配置失败: %w", err)
	}
	return nil
}

// repairPermissionsLocked 收紧存量安装的权限:老版本用 0644 写 config.yaml,
// 升级后不会自己变紧。配置本体与它的派生副本(.tmp / .bak-* / .corrupt-*)
// 装的是同一份明文密钥,一并收紧。
// 尽力而为:失败不影响加载(Windows 上 chmod 不映射 ACL,本就是 no-op)。
func (store *Store) repairPermissionsLocked() {
	_ = os.Chmod(store.path, configFileMode)
	siblings, err := filepath.Glob(store.path + ".*")
	if err != nil {
		return
	}
	for _, sibling := range siblings {
		// 只收紧普通文件:目录改 0600 会把自己锁死,符号链接则会误改链接目标。
		info, statErr := os.Lstat(sibling)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		_ = os.Chmod(sibling, configFileMode)
	}
}

func shouldPersistNormalizedConfig(raw []byte, current Config, normalized Config) bool {
	if !yamlHasKey(raw, "backendListenAddr") || !yamlHasKey(raw, "proxyListenAddr") || !yamlHasKey(raw, "relayListenAddr") {
		return true
	}
	if len(current.Providers) == 0 && len(normalized.Providers) > 0 {
		return true
	}
	if current.BackendListenAddr != normalized.BackendListenAddr || current.ProxyListenAddr != normalized.ProxyListenAddr {
		return true
	}
	if current.ProviderStreamIdleTimeout == normalized.ProviderStreamIdleTimeout {
		return false
	}
	return yamlHasKey(raw, "providerStreamIdleTimeout")
}

func yamlHasKey(raw []byte, key string) bool {
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return false
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return false
	}
	mapping := root.Content[0]
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return true
		}
	}
	return false
}
