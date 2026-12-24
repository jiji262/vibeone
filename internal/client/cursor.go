package client

import (
	"errors"
	"fmt"
	goruntime "runtime"

	"cursor/internal/cursor"
)

// 系统级 NODE_EXTRA_CA_CERTS 的写入 / 清理在 macOS 上经 launchctl 改动登录会话环境。
// 包成变量只为让测试进程替换成记录实现;生产值恒为 internal/cursor 的实现。
var (
	cursorSetSystemNodeExtraCACerts   = cursor.SetSystemNodeExtraCACerts
	cursorClearSystemNodeExtraCACerts = cursor.ClearSystemNodeExtraCACerts
)

// 写入前先检查 Cursor 的用户设置。拒绝修改时不变更 macOS 登录会话。
func (s *ProxyService) ApplyCursorProxySettings() error {
	if s == nil || s.proxy == nil {
		return fmt.Errorf("proxy is not initialized")
	}
	s.caFileMu.Lock()
	caCertPath, err := cursor.EnsureCACertFile(s.caCertPEM, s.caFilePath)
	if err == nil {
		s.caFilePath = caCertPath
	}
	s.caFileMu.Unlock()
	if err != nil {
		return fmt.Errorf("ensure ca cert file: %w", err)
	}

	proxyURL := cursor.ProxyURLFromListenAddr(s.proxy.Snapshot().ListenAddr)
	return cursor.WriteUserProxySettings(proxyURL, func() (func() error, error) {
		if goruntime.GOOS == "darwin" {
			return cursorSetSystemNodeExtraCACerts(caCertPath)
		}
		return nil, nil
	})
}

// ClearCursorSettings 只撤销取值仍属于本应用的设置，启动、停服、退出和手动还原共用。
func (s *ProxyService) ClearCursorSettings() error {
	var envErr error
	if goruntime.GOOS == "darwin" {
		envErr = cursorClearSystemNodeExtraCACerts()
	}
	_, settingsErr := cursor.ClearInjectedProxySettings(s.cursorProxyListenAddr())
	return errors.Join(envErr, settingsErr)
}
