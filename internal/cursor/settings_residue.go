package cursor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"cursor/internal/logger"
)

// 本文件服务「启动残留检测」与「全部还原」:面对的是上次会话留下、此后可能被用户改过的 settings.json。
// 与 ClearUserProxySettings(停服/退出时按键删,那时键必然是本次会话刚写的)不同,这里只认我方写入的值:
// http.proxy 指向回环地址且端口等于中继监听端口才算残留,用户自己配的代理(公司代理、本机其它端口)
// 不算残留,也绝不删。

const cursorProxySupportOn = "on"

// HasInjectedProxySettings 只读判定 settings.json 是否仍带我方注入的代理设置。
// 文件不存在或为空返回 false;读不了或解析失败返回错误(状态未知)。任何情况下都不写文件。
func HasInjectedProxySettings(listenAddr string) (bool, error) {
	settings, _, err := readCursorSettingsObject()
	if err != nil || settings == nil {
		return false, err
	}
	return isOwnProxyValue(settings["http.proxy"], listenAddr), nil
}

// ClearInjectedProxySettings 只在 http.proxy 是我方值时动手,且只删取值等于我方写入值的键,
// 返回是否改动了文件。解析失败返回错误、不写文件——WriteUserProxySettings 遇到非法文件会删掉它,
// 这里绝不能那样做。
func ClearInjectedProxySettings(listenAddr string) (bool, error) {
	settings, settingsPath, err := readCursorSettingsObject()
	if err != nil || settings == nil || !isOwnProxyValue(settings["http.proxy"], listenAddr) {
		return false, err
	}
	for _, key := range injectedCursorSettingsKeys {
		if value, exists := settings[key]; exists && isOwnSettingValue(key, value, listenAddr) {
			delete(settings, key)
		}
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, fmt.Errorf("序列化 Cursor 配置失败: %w", err)
	}
	if err := writeSettingsFileAtomic(settingsPath, append(encoded, '\n')); err != nil {
		return false, err
	}
	logger.Infof("clearInjectedCursorProxySettings: path=%s", settingsPath)
	return true, nil
}

// readCursorSettingsObject 读并解析 settings.json;不存在或为空时返回 nil 对象。
func readCursorSettingsObject() (map[string]any, string, error) {
	settingsPath, err := resolveCursorSettingsPath()
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(settingsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, settingsPath, nil
	}
	if err != nil {
		return nil, settingsPath, fmt.Errorf("读取 Cursor 配置失败: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, settingsPath, nil
	}
	settings, err := decodeCursorSettingsJSONC(data)
	if err != nil {
		return nil, settingsPath, fmt.Errorf("解析 Cursor 配置失败: %w", err)
	}
	return settings, settingsPath, nil
}

// isOwnSettingValue 判定某个注入键的当前取值是否等于 WriteUserProxySettings 写入的值。
func isOwnSettingValue(key string, value any, listenAddr string) bool {
	switch key {
	case "http.proxy", "http.proxyKerberosServicePrincipal":
		return isOwnProxyValue(value, listenAddr)
	case "http.proxySupport":
		return value == cursorProxySupportOn
	default:
		return value == true
	}
}

// isOwnProxyValue:http 地址、主机是回环地址、端口等于 listenAddr 的端口。
func isOwnProxyValue(value any, listenAddr string) bool {
	text, ok := value.(string)
	if !ok {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(text))
	if err != nil || parsed.Scheme != "http" || !isLoopbackHost(parsed.Hostname()) {
		return false
	}
	_, wantPort, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	return err == nil && wantPort != "" && parsed.Port() == wantPort
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
