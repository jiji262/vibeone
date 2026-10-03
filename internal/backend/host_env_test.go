package backend

import "testing"

// TestTabServerBaseURLTrimsEnv 钉住自建 Tab 服务地址的取值:未配置为空串,
// 配置值两端空白必须被裁掉(shell 里粘贴地址常带尾随空格,不裁会拼出非法 URL)。
func TestTabServerBaseURLTrimsEnv(t *testing.T) {
	t.Setenv(tabServerEnv, "")
	if got := tabServerBaseURL(); got != "" {
		t.Fatalf("未设置时应为空: %q", got)
	}
	t.Setenv(tabServerEnv, " https://tab.example ")
	if got := tabServerBaseURL(); got != "https://tab.example" {
		t.Fatalf("未裁掉两端空白: %q", got)
	}
}
