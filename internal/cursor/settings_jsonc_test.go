package cursor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSettingsRoundTripLeavesOtherBytesAlone(t *testing.T) {
	for name, text := range map[string]string{
		"empty":   "{}",
		"compact": `{"a":1,"url":"https://example.org/a,}","list":[1,2]}`,
		"trivia":  "\xef\xbb\xbf/*注*/ {\r\n\t// settings\r\n}\r\n",
		"nested":  `{"text":"\"/* */ ,]","nested":{"http.proxy":true,},"id":1e400,/*x*/}`,
		"line":    "{ // first\n \"editor.fontSize\": 14, // last\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeCursorSettingsFixture(t, text)
			if err := WriteUserProxySettings("http://"+testProxyListenAddr, func() (func() error, error) {
				return nil, nil
			}); err != nil {
				t.Fatal(err)
			}
			if ok, err := ClearInjectedProxySettings(testProxyListenAddr); !ok || err != nil {
				t.Fatalf("清理失败: %v", err)
			}
			if got := readSettingsBytes(t, path); got != text {
				t.Errorf("无关内容被改动: %q", got)
			}
		})
	}
}

func TestCleanupRecognizesEditedJSONC(t *testing.T) {
	const content = `{
  "http.\u0070roxy": "http://127.0.0.1:18080", // A
  "http.proxySupport": "fallback",
  "http.experimental.systemCertificatesV2": true /*x*/,
  "other": { "nested": 9007199254740993, },
  "cursor.general.disableHttp2": true, // B
}`
	path := writeCursorSettingsFixture(t, content)
	if ok, err := ClearInjectedProxySettings(testProxyListenAddr); !ok || err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	got := readSettingsBytes(t, path)
	for _, keep := range []string{"// A", "/*x*/", "// B", `"http.proxySupport": "fallback"`, `"other": { "nested": 9007199254740993, }`} {
		if !strings.Contains(got, keep) {
			t.Errorf("没有保留 %q", keep)
		}
	}
	if strings.Contains(got, "18080") || strings.Contains(got, "disableHttp2") || strings.Contains(got, "systemCertificatesV2") {
		t.Errorf("需清理的字段仍存在: %s", got)
	}
}

func TestCursorSettingsDoNotReplaceSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 创建符号链接可能要求管理员权限")
	}
	path := writeCursorSettingsFixture(t, ourCursorSettings)
	target := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := WriteUserProxySettings("http://"+testProxyListenAddr, func() (func() error, error) {
		t.Fatal("路径不安全时不应设置环境变量")
		return nil, nil
	}); err == nil {
		t.Error("写入应拒绝符号链接")
	}
	if changed, err := ClearInjectedProxySettings(testProxyListenAddr); changed || err == nil {
		t.Error("清理应拒绝符号链接")
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 || readSettingsBytes(t, target) != ourCursorSettings {
		t.Fatal("不应改动链接或它指向的文件")
	}
}
