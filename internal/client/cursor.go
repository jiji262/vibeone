package client

import (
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

// ApplyCursorProxySettings 是「会话态」单元：随服务 start / stop，不触碰信任库。
//
// 与 ClearCursorSettings 严格对称。NODE_EXTRA_CA_CERTS 归这里而不是信任单元，
// 依据就是这个对称性：ClearCursorSettings 在每次退出无条件清它，
// 若把 set 挪进「用户点击才跑」的信任单元，会形成「退出清、启动不设」的不对称，
// 导致 Cursor 的 Node 侧丢掉 CA 而 Electron 侧仍正常 —— 半坏且极难归因。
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

	if goruntime.GOOS == "darwin" {
		// SetSystemNodeExtraCACerts 在 Windows 返回「不支持的系统」错误，
		// 必须留在 darwin 分支内，不能提到外面。
		if err := cursorSetSystemNodeExtraCACerts(caCertPath); err != nil {
			return fmt.Errorf("set node extra ca certs: %w", err)
		}
	}

	if err := cursor.WriteUserProxySettings(cursor.ProxyURLFromListenAddr(s.proxy.Snapshot().ListenAddr)); err != nil {
		return err
	}
	return nil
}

// ClearCursorSettings 用于处理与 ClearCursorSettings 相关的逻辑。
func (s *ProxyService) ClearCursorSettings() error {
	if goruntime.GOOS == "darwin" {
		if err := cursorClearSystemNodeExtraCACerts(); err != nil {
			return err
		}
	}
	if err := cursor.ClearUserProxySettings(); err != nil {
		return err
	}
	return nil
}

// GetDeviceID 用于处理与 GetDeviceID 相关的逻辑。
func (s *ProxyService) GetDeviceID() (string, error) {
	return cursor.GetDeviceID()
}
