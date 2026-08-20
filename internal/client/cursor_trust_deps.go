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
type trustBackend struct {
	PlatformSupportsCAInstall func() bool
	ListOurCACerts            func(context.Context) ([]cursor.InstalledCACert, error)
	InstalledLegacySharedCAs  func(context.Context) []string
	EnsureCACertFile          func(certPEM []byte, currentPath string) (string, error)
	RemoveCACertByFingerprint func(context.Context, string) error
	InstallCACert             func(ctx context.Context, certPEM []byte, certPath string) error
	ClearCursorSettings       func(*ProxyService) error
	ApplyProxySettings        func(*ProxyService) error
	ProxyRunning              func(*ProxyService) bool
}

func defaultTrustBackend() trustBackend {
	return trustBackend{
		PlatformSupportsCAInstall: cursor.PlatformSupportsCAInstall,
		ListOurCACerts:            cursor.ListOurCACerts,
		InstalledLegacySharedCAs:  cursor.InstalledLegacySharedCAs,
		EnsureCACertFile:          cursor.EnsureCACertFile,
		RemoveCACertByFingerprint: cursor.RemoveCACertByFingerprint,
		InstallCACert:             cursor.InstallCACert,
		ClearCursorSettings:       (*ProxyService).ClearCursorSettings,
		ApplyProxySettings:        (*ProxyService).ApplyCursorProxySettings,
		// 与 lifecycle_start.go 的启动判据同源。写成可替换的 seam 而不是直接调用，
		// 是因为 mitm.ProxyServer 的运行标志是未导出的 httpServer 字段：
		// 测试无法在不真正绑定端口的前提下造出「运行中」的实例。
		ProxyRunning: func(s *ProxyService) bool { return s.proxy != nil && s.proxy.IsRunning() },
	}
}

var trustOps = defaultTrustBackend()
