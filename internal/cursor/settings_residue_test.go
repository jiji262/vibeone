package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const testProxyListenAddr = "127.0.0.1:18080"

// ourCursorSettings 是 WriteUserProxySettings 按默认监听地址写进去的五个键。
const ourCursorSettings = `{
  "editor.fontSize": 14,
  "http.proxy": "http://127.0.0.1:18080",
  "http.proxyKerberosServicePrincipal": "http://127.0.0.1:18080",
  "http.proxySupport": "on",
  "cursor.general.disableHttp2": true,
  "http.experimental.systemCertificatesV2": true
}
`

// writeCursorSettingsFixture 在隔离 HOME 下写 Cursor 的 settings.json,返回路径。
func writeCursorSettingsFixture(t *testing.T, content string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", "")
	path, err := resolveCursorSettingsPath()
	if err != nil {
		t.Fatalf("resolveCursorSettingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写 settings.json 失败: %v", err)
	}
	return path
}

func readSettingsBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 settings.json 失败: %v", err)
	}
	return string(data)
}

func TestHasInjectedProxySettingsDetectsOwnLoopbackProxy(t *testing.T) {
	for _, proxy := range []string{"http://127.0.0.1:18080", "http://localhost:18080", "http://[::1]:18080"} {
		writeCursorSettingsFixture(t, `{"http.proxy": "`+proxy+`"}`)
		found, err := HasInjectedProxySettings(testProxyListenAddr)
		if err != nil || !found {
			t.Fatalf("http.proxy=%s 应判为我方残留, got found=%t err=%v", proxy, found, err)
		}
	}
}

// 公司代理、本机其它端口的代理(如 Clash 7890)都是用户自己的设置,不是残留。
func TestHasInjectedProxySettingsIgnoresUserOwnProxy(t *testing.T) {
	for _, proxy := range []string{"http://proxy.corp.example:8080", "http://127.0.0.1:7890", "http://10.0.0.1:18080", "socks5://127.0.0.1:18080",
		"http://example@127.0.0.1:18080", "http://127.0.0.1:18080/path",
		"http://127.0.0.1:18080?mode=custom", "http://127.0.0.1:18080/#custom"} {
		writeCursorSettingsFixture(t, `{"http.proxy": "`+proxy+`", "http.proxySupport": "on"}`)
		found, err := HasInjectedProxySettings(testProxyListenAddr)
		if err != nil || found {
			t.Fatalf("http.proxy=%s 是用户自己的代理,不应判为残留, got found=%t err=%v", proxy, found, err)
		}
	}
}

func TestHasInjectedProxySettingsMissingOrEmptyFileIsClean(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	if found, err := HasInjectedProxySettings(testProxyListenAddr); err != nil || found {
		t.Fatalf("文件不存在应为无残留, got found=%t err=%v", found, err)
	}
	writeCursorSettingsFixture(t, "  \n")
	if found, err := HasInjectedProxySettings(testProxyListenAddr); err != nil || found {
		t.Fatalf("空文件应为无残留, got found=%t err=%v", found, err)
	}
}

// 只读检测在非法 JSONC 下报错，文件逐字节不变。
func TestHasInjectedProxySettingsIsReadOnly(t *testing.T) {
	for _, content := range []string{`{ "http.proxy": "http://127.0.0.1:18080", /* 未闭合`, ourCursorSettings} {
		path := writeCursorSettingsFixture(t, content)
		_, err := HasInjectedProxySettings(testProxyListenAddr)
		if content != ourCursorSettings && err == nil {
			t.Fatal("非法 JSONC 应返回错误(状态未知)")
		}
		if got := readSettingsBytes(t, path); got != content {
			t.Fatalf("检测改动了文件:\n got %q\nwant %q", got, content)
		}
	}
}

func TestClearInjectedProxySettingsRemovesOnlyOwnValues(t *testing.T) {
	path := writeCursorSettingsFixture(t, ourCursorSettings)
	changed, err := ClearInjectedProxySettings(testProxyListenAddr)
	if err != nil || !changed {
		t.Fatalf("应清掉我方键, got changed=%t err=%v", changed, err)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(readSettingsBytes(t, path)), &settings); err != nil {
		t.Fatalf("清理后的文件不是合法 JSON: %v", err)
	}
	if len(settings) != 1 || settings["editor.fontSize"] != float64(14) {
		t.Fatalf("只应保留用户自己的键, got %v", settings)
	}
}

// http.proxy 仍是我方值,但用户把其它键改成了自己的值:只删取值等于我方写入值的键。
func TestClearInjectedProxySettingsKeepsKeysWithForeignValues(t *testing.T) {
	path := writeCursorSettingsFixture(t, `{
  "http.proxy": "http://127.0.0.1:18080",
  "http.proxySupport": "fallback",
  "cursor.general.disableHttp2": false
}`)
	if _, err := ClearInjectedProxySettings(testProxyListenAddr); err != nil {
		t.Fatalf("ClearInjectedProxySettings: %v", err)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(readSettingsBytes(t, path)), &settings); err != nil {
		t.Fatalf("清理后的文件不是合法 JSON: %v", err)
	}
	if _, exists := settings["http.proxy"]; exists {
		t.Fatal("我方 http.proxy 应被删除")
	}
	if settings["http.proxySupport"] != "fallback" || settings["cursor.general.disableHttp2"] != false {
		t.Fatalf("用户改过的键不应被删除, got %v", settings)
	}
}

// 用户自己的公司代理连同 proxySupport=on 一起保留,文件逐字节不变。
func TestClearInjectedProxySettingsKeepsUserOwnProxy(t *testing.T) {
	content := `{
  // 公司代理
  "http.proxy": "http://proxy.corp.example:8080",
  "http.proxySupport": "on",
  "cursor.general.disableHttp2": true,
}`
	path := writeCursorSettingsFixture(t, content)
	changed, err := ClearInjectedProxySettings(testProxyListenAddr)
	if err != nil || changed {
		t.Fatalf("用户自己的代理不应被清理, got changed=%t err=%v", changed, err)
	}
	if got := readSettingsBytes(t, path); got != content {
		t.Fatalf("文件被改动:\n got %q\nwant %q", got, content)
	}
}

func TestClearInjectedProxySettingsNeverWritesInvalidFile(t *testing.T) {
	content := `{ "http.proxy": "http://127.0.0.1:18080", "broken`
	path := writeCursorSettingsFixture(t, content)
	if _, err := ClearInjectedProxySettings(testProxyListenAddr); err == nil {
		t.Fatal("非法文件应返回错误")
	}
	if got := readSettingsBytes(t, path); got != content {
		t.Fatalf("非法文件被改写或删除:\n got %q\nwant %q", got, content)
	}
}
