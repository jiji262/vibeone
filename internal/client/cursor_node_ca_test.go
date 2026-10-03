package client

import (
	"runtime"
	"slices"
	"testing"
)

// 退出 / 停止路径必须清掉 macOS 登录会话里的 NODE_EXTRA_CA_CERTS,否则 Cursor 的 Node 侧
// 在应用退出后仍指向我们的 CA 文件。
func TestClearCursorSettingsClearsSystemNodeExtraCACerts(t *testing.T) {
	takeNodeCACertCalls()
	if err := (&ProxyService{}).ClearCursorSettings(); err != nil {
		t.Fatalf("ClearCursorSettings: %v", err)
	}
	var want []string
	if runtime.GOOS == "darwin" {
		want = []string{"clear"}
	}
	if got := takeNodeCACertCalls(); !slices.Equal(got, want) {
		t.Fatalf("NODE_EXTRA_CA_CERTS 调用 = %v, want %v", got, want)
	}
}
