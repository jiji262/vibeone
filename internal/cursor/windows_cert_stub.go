//go:build !windows && !darwin

package cursor

import (
	"context"
	"fmt"
)

// PlatformSupportsCAInstall 报告当前平台能否自动安装 CA。
//
// Linux 各发行版信任库路径与工具差异大且需要 sudo，本项目不做自动安装。
// 上层门禁对 Supported=false 一律放行（维持现状），不因此关闭 Cursor 接管。
func PlatformSupportsCAInstall() bool { return false }

// ListOurCACerts 在不支持的平台上恒返回空集。
func ListOurCACerts(context.Context, ...string) ([]InstalledCACert, error) { return nil, nil }

// RemoveCACertByFingerprint 在不支持的平台上是 no-op。
func RemoveCACertByFingerprint(context.Context, string) error { return nil }

// InstallCACert 在不支持的平台上显式报错，不静默成功。
func InstallCACert(_ context.Context, _ []byte, certPath string) error {
	return fmt.Errorf("当前平台暂不支持自动安装 CA，请手动导入 %s", certPath)
}

// ApplyTrustChanges 在不支持的平台上与 InstallCACert 同样显式报错，不静默成功；
// 只清理不安装的变更集则是 no-op（RemoveCACertByFingerprint 本就是 no-op）。
func ApplyTrustChanges(ctx context.Context, change TrustChangeSet) error {
	if change.InstallCertPath == "" {
		return nil
	}
	return InstallCACert(ctx, change.InstallCertPEM, change.InstallCertPath)
}

// EnsureLegacySharedCACertRemoved is a no-op on unsupported platforms.
func EnsureLegacySharedCACertRemoved() error { return nil }

// InstalledLegacySharedCAs 在不支持的平台上恒为空。
func InstalledLegacySharedCAs(context.Context) []string { return nil }
