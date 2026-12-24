package cursor

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// 启停、退出和手动还原共用读改写锁，避免互相覆盖。
var cursorSettingsMu sync.Mutex

// WriteUserProxySettings 仅在配置有效且没有用户自定义值时执行会话设置。
func WriteUserProxySettings(proxyURL string, prepareSession func() (func() error, error)) error {
	cursorSettingsMu.Lock()
	defer cursorSettingsMu.Unlock()
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return errors.New("代理地址为空")
	}
	settings, path, err := readCursorSettingsObject()
	if err != nil {
		return err
	}
	if settings == nil {
		settings = &settingsDocument{data: []byte("{}\n")}
	}
	missing, err := missingProxySettings(settings.values, proxyURL)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建 Grok Build 配置目录失败: %w", err)
	}
	if len(missing) == 0 {
		_, err := prepareSession()
		return err
	}
	data, err := settings.add(missing)
	if err != nil {
		return err
	}
	undo, err := prepareSession()
	if err != nil {
		return err
	}
	err = settings.save(path, data)
	if err != nil && undo != nil {
		return errors.Join(err, undo())
	}
	return err
}

func missingProxySettings(settings map[string]any, proxyURL string) (map[string]any, error) {
	owned := ownsProxySettings(settings, proxyURL)
	targets := map[string]any{
		"http.proxy":                             proxyURL,
		"http.proxyKerberosServicePrincipal":     proxyURL,
		"http.proxySupport":                      cursorProxySupportOn,
		"cursor.general.disableHttp2":            true,
		"http.experimental.systemCertificatesV2": true,
	}
	missing := make(map[string]any)
	for _, key := range injectedCursorSettingsKeys {
		value, exists := settings[key]
		if exists && (!owned || value != targets[key]) {
			return nil, fmt.Errorf("Grok Build 已有自定义设置 %s，已保留原配置，请先确认代理设置", key)
		}
		if !exists {
			missing[key] = targets[key]
		}
	}
	return missing, nil
}

// 再次校验编辑结果。用户在读写间隙保存了设置时不覆盖。
func (doc *settingsDocument) save(path string, data []byte) error {
	if _, err := decodeCursorSettingsJSONC(data); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !bytes.Equal(current, doc.original) || doc.existed != (err == nil) {
		return errors.New("Grok Build 配置已更新，请重试")
	}
	return writeSettingsFileAtomic(path, data)
}
