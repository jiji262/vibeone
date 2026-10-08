package netproxy

import "testing"

// 本文件是「跟随系统」(默认)行为的钉子:期望值按引入手动代理之前的代码逐字段写死。
// 新增任何代理来源后,这几种输入下的快照与选路结果都必须一字不差。

const pinnedNoProxy = "localhost,127.0.0.1,::1"

func TestPinnedSystemProxySnapshot(t *testing.T) {
	clearProxyEnv(t)
	stubSystemProxy(t, systemProxyConfig{
		Source:        "macos",
		HTTPProxy:     "http://10.1.2.3:8080",
		HTTPSProxy:    "http://10.1.2.3:8443",
		Bypass:        []string{"*.corp.example", "<local>"},
		ExcludeSimple: true,
	})
	resolver := &proxyResolver{}
	want := snapshotView{
		source:        "system",
		active:        true,
		description:   "source=system http=http://10.1.2.3:8080 https=http://10.1.2.3:8443 no_proxy=configured exclude_simple=true",
		key:           "system|http://10.1.2.3:8080|http://10.1.2.3:8443|" + pinnedNoProxy + ",*.corp.example|true|false|",
		httpProxy:     "http://10.1.2.3:8080",
		httpsProxy:    "http://10.1.2.3:8443",
		hasProxyFunc:  true,
		systemBypass:  "*.corp.example,<local>",
		excludeSimple: true,
	}
	if got := viewOf(resolver.currentSnapshot()); got != want {
		t.Fatalf("系统代理快照漂移:\n got  %+v\n want %+v", got, want)
	}
	routes := map[string]string{
		"https://api.example.com/v1": "http://10.1.2.3:8443",
		"http://api.example.com/":    "http://10.1.2.3:8080",
		"https://x.corp.example/":    "",
		"http://intranet/":           "",
		"http://127.0.0.1:18081/":    "",
		"http://localhost:18090/":    "",
	}
	for target, wantProxy := range routes {
		if got := proxyFor(t, resolver, target); got != wantProxy {
			t.Fatalf("%s 选路漂移: got %q want %q", target, got, wantProxy)
		}
	}
}

func TestPinnedEnvProxySnapshot(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "http://user:secret@proxy.local:3128")
	stubSystemProxy(t, systemProxyConfig{Source: "macos", HTTPProxy: "http://10.1.2.3:8080"})
	resolver := &proxyResolver{}
	want := snapshotView{
		source:       "env",
		active:       true,
		description:  "source=env http=none https=http://proxy.local:3128 no_proxy=configured",
		key:          "env||http://proxy.local:3128|" + pinnedNoProxy + "|false|false|",
		httpsProxy:   "http://proxy.local:3128",
		hasProxyFunc: true,
	}
	if got := viewOf(resolver.currentSnapshot()); got != want {
		t.Fatalf("环境变量代理快照漂移:\n got  %+v\n want %+v", got, want)
	}
	if got := proxyFor(t, resolver, "https://api.example.com/"); got != "http://user:secret@proxy.local:3128" {
		t.Fatalf("环境变量代理选路漂移: %q", got)
	}
}

func TestPinnedDirectSnapshots(t *testing.T) {
	cases := []struct {
		name   string
		system systemProxyConfig
		want   snapshotView
		status Status
	}{
		{
			name:   "无代理",
			system: systemProxyConfig{Source: "macos"},
			want:   snapshotView{source: "none", description: "source=direct", key: "direct|false||"},
			status: Status{Source: "direct", Description: "source=direct"},
		},
		{
			name:   "PAC 被忽略",
			system: systemProxyConfig{Source: "macos", PACEnabled: true, PACURL: "http://wpad/proxy.pac"},
			want: snapshotView{
				source: "system-pac-ignored", description: "source=direct pac=ignored",
				key: "direct|true|http://wpad/proxy.pac|", pacIgnored: true,
			},
			status: Status{Source: "direct", Description: "source=direct pac=ignored", PACIgnored: true},
		},
		{
			name:   "读取失败",
			system: systemProxyConfig{Source: "macos", LoadErrMessage: "exit_status_1"},
			want: snapshotView{
				source: "direct", description: "source=direct load_error=exit_status_1",
				key: "direct|false||exit_status_1", loadErrMessage: "exit_status_1",
			},
			status: Status{Source: "direct", Description: "source=direct load_error=exit_status_1", LoadError: "exit_status_1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearProxyEnv(t)
			stubSystemProxy(t, tc.system)
			resolver := &proxyResolver{}
			snapshot := resolver.currentSnapshot()
			if got := viewOf(snapshot); got != tc.want {
				t.Fatalf("直连快照漂移:\n got  %+v\n want %+v", got, tc.want)
			}
			if got := statusFromSnapshot(snapshot); got != tc.status {
				t.Fatalf("直连状态漂移:\n got  %+v\n want %+v", got, tc.status)
			}
			if got := proxyFor(t, resolver, "https://api.example.com/"); got != "" {
				t.Fatalf("直连时不应选代理: %q", got)
			}
		})
	}
}

func TestPinnedSystemStatus(t *testing.T) {
	clearProxyEnv(t)
	stubSystemProxy(t, systemProxyConfig{Source: "macos", SOCKSProxy: "socks5://10.9.9.9:1080"})
	want := Status{
		Source:           "system",
		Active:           true,
		UsingSystemProxy: true,
		HTTPProxy:        "socks5://10.9.9.9:1080",
		HTTPSProxy:       "socks5://10.9.9.9:1080",
		Description:      "source=system http=socks5://10.9.9.9:1080 https=socks5://10.9.9.9:1080 no_proxy=configured",
	}
	if got := statusFromSnapshot((&proxyResolver{}).currentSnapshot()); got != want {
		t.Fatalf("系统 SOCKS 状态漂移:\n got  %+v\n want %+v", got, want)
	}
}
