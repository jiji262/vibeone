package netproxy

import (
	"encoding/json"
	"strings"
	"testing"
)

const manualProxyURL = "http://10.0.0.9:7890"

// newResolverWith 建一个独立 resolver 并设入给定设置,不碰进程级的 defaultResolver。
func newResolverWith(t *testing.T, settings Settings) *proxyResolver {
	t.Helper()
	normalized, err := NormalizeSettings(settings)
	if err != nil {
		t.Fatalf("NormalizeSettings(%+v): %v", settings, err)
	}
	resolver := &proxyResolver{}
	resolver.applySettings(normalized)
	return resolver
}

// 旧行为钉子:显式选「跟随系统」与从未设置过,快照与选路都等于默认 resolver。
func TestSystemModeMatchesDefaultResolver(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("NO_PROXY", "*.internal.example")
	stubSystemProxy(t, systemProxyConfig{
		Source: "macos", HTTPProxy: "http://10.1.2.3:8080", Bypass: []string{"*.corp.example"}, ExcludeSimple: true,
	})
	want := viewOf((&proxyResolver{}).currentSnapshot())
	for _, settings := range []Settings{{}, {Mode: ModeSystem}, {Mode: " System ", URL: manualProxyURL}} {
		resolver := newResolverWith(t, settings)
		if got := viewOf(resolver.currentSnapshot()); got != want {
			t.Fatalf("%+v 下快照漂移:\n got  %+v\n want %+v", settings, got, want)
		}
		if got := proxyFor(t, resolver, "http://api.example.com/"); got != "http://10.1.2.3:8080" {
			t.Fatalf("%+v 下选路漂移: %q", settings, got)
		}
	}
}

// 已是「跟随系统」时再次设入同样的设置,不重建快照(启动时读到 system 不应多做一次系统代理读取)。
func TestApplyingSameRouteDoesNotRebuild(t *testing.T) {
	clearProxyEnv(t)
	calls := 0
	previous := systemProxyLoader
	systemProxyLoader = func() systemProxyConfig { calls++; return systemProxyConfig{Source: "macos"} }
	t.Cleanup(func() { systemProxyLoader = previous })

	resolver := &proxyResolver{}
	resolver.applySettings(Settings{Mode: ModeSystem})
	resolver.applySettings(Settings{Mode: ModeSystem, URL: manualProxyURL})
	if calls != 0 {
		t.Fatalf("选路未变时不应重读系统代理,实际读了 %d 次", calls)
	}
	if got := resolver.settingsSnapshot(); got.URL != manualProxyURL {
		t.Fatalf("跟随系统时也应记住填过的地址: %+v", got)
	}
}

func TestManualProxyOverridesEnvAndSystem(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "http://env-proxy.local:3128")
	t.Setenv("HTTP_PROXY", "http://env-proxy.local:3128")
	stubSystemProxy(t, systemProxyConfig{Source: "macos", HTTPProxy: "http://10.1.2.3:8080", HTTPSProxy: "http://10.1.2.3:8080"})
	resolver := newResolverWith(t, Settings{Mode: ModeManual, URL: manualProxyURL})

	for _, target := range []string{"https://api.example.com/v1", "http://api.example.com/"} {
		if got := proxyFor(t, resolver, target); got != manualProxyURL {
			t.Fatalf("%s 应走手动代理,实际 %q", target, got)
		}
	}
	want := Status{
		Source:      "manual",
		Active:      true,
		HTTPProxy:   manualProxyURL,
		HTTPSProxy:  manualProxyURL,
		Description: "source=manual http=" + manualProxyURL + " https=" + manualProxyURL + " no_proxy=configured",
	}
	if got := statusFromSnapshot(resolver.currentSnapshot()); got != want {
		t.Fatalf("手动代理状态:\n got  %+v\n want %+v", got, want)
	}
}

func TestManualProxySkipsLoopbackTargets(t *testing.T) {
	clearProxyEnv(t)
	stubSystemProxy(t, systemProxyConfig{Source: "macos"})
	resolver := newResolverWith(t, Settings{Mode: ModeManual, URL: "socks5h://127.0.0.1:7891"})
	for _, target := range []string{"http://127.0.0.1:18081/v1", "http://localhost:18090/", "http://[::1]:8080/"} {
		if got := proxyFor(t, resolver, target); got != "" {
			t.Fatalf("回环目标 %s 不应走手动代理,实际 %q", target, got)
		}
	}
	if got := proxyFor(t, resolver, "https://api.example.com/"); got != "socks5h://127.0.0.1:7891" {
		t.Fatalf("非回环目标应走手动代理,实际 %q", got)
	}
}

func TestDirectModeIgnoresEnvAndSystem(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "http://env-proxy.local:3128")
	stubSystemProxy(t, systemProxyConfig{Source: "macos", HTTPSProxy: "http://10.1.2.3:8080"})
	resolver := newResolverWith(t, Settings{Mode: ModeDirect})
	if got := proxyFor(t, resolver, "https://api.example.com/"); got != "" {
		t.Fatalf("直连模式不应选代理,实际 %q", got)
	}
	status := statusFromSnapshot(resolver.currentSnapshot())
	if status.Source != "direct" || status.Active || status.UsingEnvProxy || status.UsingSystemProxy {
		t.Fatalf("直连模式状态: %+v", status)
	}
}

func TestNormalizeSettingsAcceptsAndCanonicalizes(t *testing.T) {
	cases := map[string]Settings{
		"127.0.0.1:7890":               {Mode: ModeManual, URL: "http://127.0.0.1:7890"},
		" HTTPS://proxy.example:443/ ": {Mode: ModeManual, URL: "https://proxy.example:443"},
		"SOCKS5H://Proxy.Local:1080":   {Mode: ModeManual, URL: "socks5h://Proxy.Local:1080"},
		"socks5://[::1]:1080":          {Mode: ModeManual, URL: "socks5://[::1]:1080"},
		"http://127.0.0.1:18083":       {Mode: ModeManual, URL: "http://127.0.0.1:18083"},
		"http://192.168.1.10:18080":    {Mode: ModeManual, URL: "http://192.168.1.10:18080"},
	}
	for raw, want := range cases {
		got, err := NormalizeSettings(Settings{Mode: " Manual ", URL: raw})
		if err != nil || got != want {
			t.Fatalf("%q: got %+v err %v, want %+v", raw, got, err, want)
		}
	}
	if got, err := NormalizeSettings(Settings{Mode: ModeDirect, URL: "not a proxy"}); err != nil || got != (Settings{Mode: ModeDirect}) {
		t.Fatalf("非手动模式下无效地址应丢弃而非报错: %+v %v", got, err)
	}
}

func TestNormalizeSettingsRejects(t *testing.T) {
	rejected := map[string]Settings{
		"未知模式":    {Mode: "pac"},
		"手动但未填地址": {Mode: ModeManual},
		"带账号密码":   {Mode: ModeManual, URL: "http://user:secret@10.0.0.9:7890"},
		"只有用户名":   {Mode: ModeManual, URL: "socks5://secret@10.0.0.9:1080"},
		"不支持的协议":  {Mode: ModeManual, URL: "ftp://10.0.0.9:21"},
		"缺端口":     {Mode: ModeManual, URL: "http://10.0.0.9"},
		"端口越界":    {Mode: ModeManual, URL: "http://10.0.0.9:70000"},
		"带路径":     {Mode: ModeManual, URL: "http://10.0.0.9:7890/proxy"},
		"带查询":     {Mode: ModeManual, URL: "http://10.0.0.9:7890/?a=1"},
		"指向 MITM": {Mode: ModeManual, URL: "http://127.0.0.1:18080"},
		"指向中继":    {Mode: ModeManual, URL: "socks5://localhost:18081"},
		"指向用量接收":  {Mode: ModeManual, URL: "http://0.0.0.0:18082"},
		"指向后端":    {Mode: ModeManual, URL: "http://[::1]:18090"},
	}
	for name, input := range rejected {
		_, err := NormalizeSettings(input)
		if err == nil {
			t.Fatalf("%s 应被拒绝: %+v", name, input)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s 的错误信息带出了凭据: %v", name, err)
		}
	}
}

// 拒绝的设置不得改动当前状态;状态与日志里都不能出现凭据。
func TestRejectedSettingsKeepStateAndLeakNothing(t *testing.T) {
	clearProxyEnv(t)
	stubSystemProxy(t, systemProxyConfig{Source: "macos"})
	useDefaultSettings(t, Settings{Mode: ModeManual, URL: manualProxyURL})

	if err := SetManualProxy(Settings{Mode: ModeManual, URL: "http://user:secret@10.0.0.8:7890"}); err == nil {
		t.Fatal("带凭据的地址应被拒绝")
	}
	if got := CurrentSettings(); got != (Settings{Mode: ModeManual, URL: manualProxyURL}) {
		t.Fatalf("被拒绝后设置不应改变: %+v", got)
	}
	encoded, err := json.Marshal(CurrentStatus())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "@") {
		t.Fatalf("状态里出现了凭据: %s", encoded)
	}
}
