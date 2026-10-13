package client

import (
	"context"

	"cursor/internal/cursor"
)

// trustBackend 把 cursor_trust.go 依赖的平台调用收拢成一个可替换的结构体。
//
// 存在的理由是可测性：EnsureCursorCATrust / RemoveCursorCATrust 的正确性主要在
// 「调用顺序」上——先清代理设置再删信任、先清残留再装新证书。顺序无法用源码文本
// 断言验证：那只能证明某行字符串还在文件里，不能证明两行的先后关系。
//
// 只收拢有副作用的平台调用，外加它们的前置判据 ProxyRunning。certs.FingerprintSHA256 /
// FingerprintSHA1 / NotAfterRFC3339 是对 s.caCertPEM 的纯函数，喂不同的 PEM 就能覆盖，
// 不需要注入。
//
// 没有 RemoveCACertByFingerprint 字段：两条编排路径（安装/移除）都改走批量的
// ApplyTrustChanges 之后，逐个删除已经没有生产调用方——平台层的
// cursor.RemoveCACertByFingerprint 函数本身仍在（被 ApplyTrustChanges 内部
// 及 EnsureLegacySharedCACertRemoved 使用），只是不再需要经这层注入 seam 替换。
type trustBackend struct {
	PlatformSupportsCAInstall func() bool
	ListOurCACerts            func(context.Context, ...string) ([]cursor.InstalledCACert, error)
	InstalledLegacySharedCAs  func(context.Context) []string
	EnsureCACertFile          func(certPEM []byte, currentPath string) (string, error)
	ApplyTrustChanges         func(context.Context, cursor.TrustChangeSet) error
	ClearCursorSettings       func(*ProxyService) error
	ApplyProxySettings        func(*ProxyService) error
	// InjectCursorAccount / RestoreCursorAccount 覆盖与还原 Cursor 的登录缓存。
	// 与写 / 清 settings.json 同一道门：注入前必须已经决定要接管，
	// 清理时必须把用户原来的登录态还回去。
	InjectCursorAccount  func(*ProxyService) error
	RestoreCursorAccount func(*ProxyService) error
	ProxyRunning         func(*ProxyService) bool
}

func defaultTrustBackend() trustBackend {
	return trustBackend{
		PlatformSupportsCAInstall: cursor.PlatformSupportsCAInstall,
		ListOurCACerts:            cursor.ListOurCACerts,
		InstalledLegacySharedCAs:  cursor.InstalledLegacySharedCAs,
		EnsureCACertFile:          cursor.EnsureCACertFile,
		ApplyTrustChanges:         cursor.ApplyTrustChanges,
		ClearCursorSettings:       (*ProxyService).ClearCursorSettings,
		ApplyProxySettings:        (*ProxyService).ApplyCursorProxySettings,
		InjectCursorAccount:       (*ProxyService).injectCursorAccountState,
		RestoreCursorAccount:      (*ProxyService).restoreCursorAccountState,
		// 与 lifecycle_start.go 的启动判据同源。写成可替换的 seam 而不是直接调用，
		// 是因为 mitm.ProxyServer 的运行标志是未导出的 httpServer 字段：
		// 测试无法在不真正绑定端口的前提下造出「运行中」的实例。
		ProxyRunning: func(s *ProxyService) bool { return s.proxy != nil && s.proxy.IsRunning() },
	}
}

var trustOps = defaultTrustBackend()
