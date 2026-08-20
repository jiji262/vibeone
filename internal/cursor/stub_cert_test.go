//go:build !windows && !darwin

package cursor

import (
	"context"
	"testing"
)

func TestPlatformReportsUnsupported(t *testing.T) {
	if PlatformSupportsCAInstall() {
		t.Fatal("非 macOS/Windows 平台不支持自动安装 CA")
	}
}

// 枚举返回空集而不是错误：上层据此把 Trusted 判为 false，
// 但门禁会因 Supported=false 放行，不影响 Linux 现有行为。
func TestListOurCACertsReturnsEmptyOnUnsupported(t *testing.T) {
	got, err := ListOurCACerts(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("want empty+nil, got %#v / %v", got, err)
	}
}

func TestInstallCACertFailsLoudlyOnUnsupported(t *testing.T) {
	if err := InstallCACert(context.Background(), nil, "/tmp/ca.crt"); err == nil {
		t.Fatal("不支持的平台上安装必须报错，不能静默成功")
	}
}
