package client

import (
	"os"
	"testing"

	"cursor/internal/cursor"
)

const companyProxySettings = `{
  // 办公网络使用自己的代理
  "http.proxy": "http://proxy.example.invalid:8888",
  "http.proxySupport": "on",
  "cursor.general.disableHttp2": true,
  "editor.fontSize": 17,
}
`

func TestFreeDesktopKeepsForeignCursorSettings(t *testing.T) {
	for _, stage := range []string{"start", "stop", "quit", "restore"} {
		t.Run(stage, func(t *testing.T) {
			service, _ := isolatedDesktopService(t, "")
			fake := (&recordingBackend{}).backend()
			fake.ClearCursorSettings = (*ProxyService).ClearCursorSettings
			swapTrustBackend(t, fake)
			path := writeCursorUserSettings(t, os.Getenv("HOME"), companyProxySettings)
			switch stage {
			case "start":
				if _, err := service.StartProxy(); err != nil {
					t.Fatal(err)
				}
			case "stop":
				if _, err := service.StopProxy(); err != nil {
					t.Fatal(err)
				}
			case "quit":
				service.ShutdownForQuit()
			case "restore":
				if err := service.restoreCursorFootprint(); err != nil {
					t.Fatal(err)
				}
			}
			assertFileContent(t, path, companyProxySettings)
		})
	}
}

func TestCursorApplyRejectsInvalidOrForeignSettingsBeforeEnvironmentChange(t *testing.T) {
	for name, contents := range map[string]string{
		"corporate": companyProxySettings,
		"invalid":   `{"http.proxy":`,
		"existing":  `{"http.proxySupport":"fallback"}`,
	} {
		t.Run(name, func(t *testing.T) {
			service, _ := isolatedDesktopService(t, "")
			cfg, err := service.LoadUserConfig()
			if err != nil {
				t.Fatal(err)
			}
			if err := service.ensureProxy(cfg); err != nil {
				t.Fatal(err)
			}
			path := writeCursorUserSettings(t, os.Getenv("HOME"), contents)
			takeNodeCACertCalls()
			if err := service.ApplyCursorProxySettings(); err == nil {
				t.Error("配置存在冲突或解析失败时应停止写入")
			}
			if len(takeNodeCACertCalls()) != 0 {
				t.Error("拒绝写入时不应改动 NODE_EXTRA_CA_CERTS")
			}
			assertFileContent(t, path, contents)
		})
	}
}

func TestFreeDesktopRestoresCursorJSONCOnStop(t *testing.T) {
	service, _ := isolatedDesktopService(t, "")
	cfg, err := service.LoadUserConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ensureProxy(cfg); err != nil {
		t.Fatal(err)
	}
	const before = "\xef\xbb\xbf" + `{
  // 必须保留用户注释、键序、逗号与数字精度
  "theme": "http://editor.local/abc,}",
  "editor.options": { "id": 9007199254740993, },
}
`
	path := writeCursorUserSettings(t, os.Getenv("HOME"), before)
	for range 2 {
		if err := service.ApplyCursorProxySettings(); err != nil {
			t.Fatal(err)
		}
		if own, err := cursor.HasInjectedProxySettings(cfg.ProxyListenAddr); !own || err != nil {
			t.Fatalf("正常设置未生效: %v", err)
		}
	}
	if _, err := service.StopProxy(); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, path, before)
}
