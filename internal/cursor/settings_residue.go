package cursor

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"cursor/internal/logger"
)

// 自动启动、停服、退出及显式还原都可能遇到用户修改过的文件。
// 只有确认代理归属才清理，并保留用户修改过的独立字段。

const cursorProxySupportOn = "on"

// HasInjectedProxySettings 只读判定 settings.json 是否仍带我方注入的代理设置。
// 文件不存在或为空返回 false;读不了或解析失败返回错误(状态未知)。任何情况下都不写文件。
func HasInjectedProxySettings(listenAddr string) (bool, error) {
	settings, _, err := readCursorSettingsObject()
	if err != nil || settings == nil {
		return false, err
	}
	return ownsProxySettings(settings.values, ProxyURLFromListenAddr(listenAddr)), nil
}

// ClearInjectedProxySettings 只在 http.proxy 是我方值时动手,且只删取值等于我方写入值的键,
// 解析失败时拒绝修改。
func ClearInjectedProxySettings(listenAddr string) (bool, error) {
	cursorSettingsMu.Lock()
	defer cursorSettingsMu.Unlock()
	settings, settingsPath, err := readCursorSettingsObject()
	expected := ProxyURLFromListenAddr(listenAddr)
	if err != nil || settings == nil || !ownsProxySettings(settings.values, expected) {
		return false, err
	}
	remove := make(map[string]bool)
	for key, value := range settings.values {
		remove[key] = isOwnSettingValue(key, value, expected)
	}
	if err := settings.save(settingsPath, settings.remove(remove)); err != nil {
		return false, err
	}
	logger.Infof("clearInjectedCursorProxySettings: path=%s", settingsPath)
	return true, nil
}

// readCursorSettingsObject 读并解析 settings.json;不存在时返回 nil 对象。
func readCursorSettingsObject() (*settingsDocument, string, error) {
	settingsPath, err := resolveCursorSettingsPath()
	if err != nil {
		return nil, "", err
	}
	if info, err := os.Lstat(settingsPath); err == nil && !info.Mode().IsRegular() {
		return nil, settingsPath, errors.New("Grok Build 设置路径不是普通文件，已保留原状")
	}
	data, err := os.ReadFile(settingsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, settingsPath, nil
	}
	if err != nil {
		return nil, settingsPath, fmt.Errorf("读取 Grok Build 配置失败: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return &settingsDocument{data: []byte("{}\n"), original: data, existed: true}, settingsPath, nil
	}
	settings, err := decodeCursorSettingsJSONC(data)
	if err != nil {
		return nil, settingsPath, fmt.Errorf("解析 Grok Build 配置失败: %w", err)
	}
	settings.original, settings.existed = data, true
	return settings, settingsPath, nil
}

// isOwnSettingValue 判定某个注入键的当前取值是否等于 WriteUserProxySettings 写入的值。
func isOwnSettingValue(key string, value any, expected string) bool {
	switch key {
	case "http.proxy", "http.proxyKerberosServicePrincipal":
		return value == expected || matchesLocalProxy(value, expected)
	case "http.proxySupport":
		return value == cursorProxySupportOn
	default:
		return value == true
	}
}

// 本机回环代理兼容旧版的 localhost 与 IPv6 写法。自定义主机必须同时
// 匹配本应用写入的两条完整地址，不能单凭端口或单条代理项认领。
func ownsProxySettings(settings map[string]any, expected string) bool {
	proxy := settings["http.proxy"]
	if matchesLocalProxy(proxy, expected) {
		return true
	}
	return proxy == expected && settings["http.proxyKerberosServicePrincipal"] == expected
}

func matchesLocalProxy(value any, expected string) bool {
	host, port, err := net.SplitHostPort(strings.TrimPrefix(expected, "http://"))
	if err != nil || port == "" || !isLoopbackHost(host) {
		return false
	}
	text, ok := value.(string)
	if !ok {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(text))
	if err != nil || parsed.Scheme != "http" || parsed.User != nil {
		return false
	}
	return isLoopbackHost(parsed.Hostname()) && parsed.Port() == port &&
		parsed.RequestURI() == "/" && parsed.Fragment == ""
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
