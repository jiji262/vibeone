package cursor

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"cursor/internal/appdata"
)

func TestDecodeSettingsRejectsNonObject(t *testing.T) {
	for _, input := range []string{"null", "[]", "true", "// 仅有注释", "{ /* 尚未完成 ", "{,}", `{"list":[,]}`, `{"http.proxy":"first","http.proxy":"second"}`} {
		if _, err := decodeCursorSettingsJSONC([]byte(input)); err == nil {
			t.Errorf("应拒绝没有完整设置对象的内容 %q", input)
		}
	}
}

func TestClearKeepsForeignNodeCA(t *testing.T) {
	requireDarwinLaunchctl(t)
	const path = "/company/ca.pem"
	t.Setenv("NODE_EXTRA_CA_CERTS", path)
	calls := recordCommands(t, []byte(path+"\n"), nil)
	if err := ClearSystemNodeExtraCACerts(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("NODE_EXTRA_CA_CERTS") != path {
		t.Error("不应清除用户原有的进程变量")
	}
	assertSingleCommand(t, *calls, "launchctl", "getenv", "NODE_EXTRA_CA_CERTS")
}

func TestSetKeepsForeignNodeCA(t *testing.T) {
	requireDarwinLaunchctl(t)
	calls := recordCommands(t, []byte("/company/ca.pem\n"), nil)
	if _, err := SetSystemNodeExtraCACerts("/test/ca.crt"); err == nil {
		t.Fatal("不能覆盖用户的登录会话变量")
	}
	if os.Getenv("NODE_EXTRA_CA_CERTS") != "" {
		t.Error("拒绝写入后不应改动进程变量")
	}
	assertSingleCommand(t, *calls, "launchctl", "getenv", "NODE_EXTRA_CA_CERTS")
}

func TestClearSeparatesProcessAndSessionNodeCA(t *testing.T) {
	requireDarwinLaunchctl(t)
	const custom = "/custom/node.crt"
	owned := appdata.CACertFilePath()
	for _, tc := range []struct{ process, session, want string }{
		{custom, owned, custom}, {owned, custom, ""},
	} {
		t.Run(tc.want, func(t *testing.T) {
			t.Setenv(nodeCAEnv, tc.process)
			calls := recordCommands(t, []byte(tc.session), nil)
			if err := ClearSystemNodeExtraCACerts(); err != nil {
				t.Fatal(err)
			}
			if got := os.Getenv(nodeCAEnv); got != tc.want {
				t.Fatalf("进程变量为 %q，应为 %q", got, tc.want)
			}
			if tc.session == owned {
				assertNodeCommand(t, *calls, "unsetenv", nodeCAEnv)
			} else {
				assertSingleCommand(t, *calls, "launchctl", "getenv", nodeCAEnv)
			}
		})
	}
}

func TestUnavailableNodeCAQueryKeepsOriginal(t *testing.T) {
	requireDarwinLaunchctl(t)
	owned := appdata.CACertFilePath()
	t.Setenv(nodeCAEnv, owned)
	calls := recordCommands(t, nil, errors.New("unknown session"))
	if err := ClearSystemNodeExtraCACerts(); err == nil || os.Getenv(nodeCAEnv) != owned {
		t.Error("无法确认登录会话时要报错并保留环境")
	}
	assertSingleCommand(t, *calls, "launchctl", "getenv", nodeCAEnv)
}

func TestProxySettingsKeepPrivateMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 按 ACL 控制访问")
	}
	path := writeCursorSettingsFixture(t, ourCursorSettings)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ClearInjectedProxySettings(testProxyListenAddr); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("清理不能放宽用户原来的 0600 权限: %v %v", info, err)
	}
}

func TestProxySettingsKeepConcurrentEdits(t *testing.T) {
	path := writeCursorSettingsFixture(t, "{}")
	const edit = `{"editor.fontSize": 20}`
	rolledBack := false
	err := WriteUserProxySettings("http://"+testProxyListenAddr, func() (func() error, error) {
		undo := func() error { rolledBack = true; return nil }
		return undo, os.WriteFile(path, []byte(edit), 0o600)
	})
	if !rolledBack {
		t.Fatal("配置写入失败必须撤销本次会话改动")
	}
	if err == nil || readSettingsBytes(t, path) != edit {
		t.Error("写入期间出现其他编辑时必须保留用户的新值并报告冲突")
	}
}

func TestCustomListenAddressCanBeIdentifiedAndRestored(t *testing.T) {
	for _, listen := range []string{"192.0.2.1:28080", "desktop.example.invalid:28080", "[2001:db8::1]:28080", "0.0.0.0:28080"} {
		t.Run(listen, func(t *testing.T) {
			const original = `{"editor.fontSize":16}`
			path := writeCursorSettingsFixture(t, original)
			apply := func() (func() error, error) { return nil, nil }
			for range 2 {
				if err := WriteUserProxySettings(ProxyURLFromListenAddr(listen), apply); err != nil {
					t.Fatal(err)
				}
			}
			if visible, err := HasInjectedProxySettings(listen); err != nil || !visible {
				t.Fatal("已写入的代理必须在还原清单可见")
			}
			if visible, err := HasInjectedProxySettings("other.example.invalid:28080"); err != nil || visible {
				t.Fatal("仅端口相同的其他主机不能认作本应用配置")
			}
			if changed, err := ClearInjectedProxySettings(listen); err != nil || !changed {
				t.Fatalf("写入的自定义监听地址未还原: %v", err)
			}
			if readSettingsBytes(t, path) != original {
				t.Fatal("应原样保留无关设置")
			}
		})
	}
}

func TestCustomListenAddressAloneIsNotOwnership(t *testing.T) {
	const listen = "192.0.2.1:28080"
	const contents = `{"http.proxy":"http://192.0.2.1:28080","editor.fontSize":14}`
	path := writeCursorSettingsFixture(t, contents)
	if ok, err := ClearInjectedProxySettings(listen); err != nil || ok {
		t.Fatal("仅主机与端口相同不能清除用户自设的非回环代理")
	}
	err := WriteUserProxySettings(ProxyURLFromListenAddr(listen), func() (func() error, error) {
		t.Fatal("遇到独立代理时不得修改环境")
		return nil, nil
	})
	if err == nil || readSettingsBytes(t, path) != contents {
		t.Fatal("必须保留用户自设的非回环代理")
	}
	if !strings.Contains(err.Error(), "Grok Build 已有自定义设置 http.proxy") {
		t.Fatalf("冲突提示应指明工具与设置项: %v", err)
	}
}
