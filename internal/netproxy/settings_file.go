package netproxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"cursor/internal/logger"
)

// network.json 独立于 config.yaml:不进配置归一化、不经前端保存往返,旧版本完全无感。
// 删除它或选回「跟随系统」就完全回到引入手动代理之前的行为。
const (
	settingsFileVersion = 1
	settingsFilePerm    = 0o600
	settingsDirPerm     = 0o700
	settingsTempPattern = ".network-*.json.tmp"
)

var errSettingsFileVersion = errors.New("不认识的 network.json 版本")

type settingsFile struct {
	Version int    `json:"version"`
	Mode    string `json:"mode"`
	URL     string `json:"url,omitempty"`
}

// LoadSettingsFile 读取并校验代理设置文件。文件不存在时 found=false、不报错;
// 损坏、版本未知或内容不合法时返回跟随系统与错误(错误不含文件里的地址)。
func LoadSettingsFile(path string) (Settings, bool, error) {
	system := Settings{Mode: ModeSystem}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return system, false, nil
	}
	if err != nil {
		return system, true, err
	}
	var stored settingsFile
	if err := json.Unmarshal(raw, &stored); err != nil {
		return system, true, fmt.Errorf("解析 %s: %w", path, err)
	}
	if stored.Version != settingsFileVersion {
		return system, true, fmt.Errorf("%w: %d", errSettingsFileVersion, stored.Version)
	}
	settings, err := NormalizeSettings(Settings{Mode: stored.Mode, URL: stored.URL})
	if err != nil {
		return system, true, err
	}
	return settings, true, nil
}

// SaveSettingsFile 以 0600 原子写入代理设置(同目录临时文件 + rename)。
func SaveSettingsFile(path string, settings Settings) error {
	normalized, err := NormalizeSettings(settings)
	if err != nil {
		return err
	}
	payload, err := json.MarshalIndent(settingsFile{
		Version: settingsFileVersion, Mode: normalized.Mode, URL: normalized.URL,
	}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, settingsDirPerm); err != nil {
		return err
	}
	return writeFileAtomic(dir, path, append(payload, '\n'))
}

func writeFileAtomic(dir string, path string, payload []byte) error {
	temp, err := os.CreateTemp(dir, settingsTempPattern)
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	_, writeErr := temp.Write(payload)
	closeErr := temp.Close()
	err = errors.Join(writeErr, closeErr, os.Chmod(tempPath, settingsFilePerm))
	if err == nil {
		err = os.Rename(tempPath, path)
	}
	if err != nil {
		_ = os.Remove(tempPath)
	}
	return err
}

// ApplySettingsFile 在启动时调用:文件不存在什么都不做;读不出或不合法时按跟随系统处理并记日志,
// 绝不阻塞启动。
func ApplySettingsFile(path string) {
	settings, found, err := LoadSettingsFile(path)
	if err != nil {
		logger.Errorf("读取网络代理设置失败，按跟随系统处理: %v", err)
		return
	}
	if !found {
		return
	}
	if err := SetManualProxy(settings); err != nil {
		logger.Errorf("应用网络代理设置失败，按跟随系统处理: %v", err)
	}
}
