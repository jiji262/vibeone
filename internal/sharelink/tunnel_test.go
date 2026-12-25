package sharelink

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// 下面几段照抄真实的 cloudflared 2026.12.2 输出,只把域名和编号换掉。
const (
	openedOutput = `2026-12-25T01:21:49Z INF Thank you for trying Cloudflare Tunnel. Doing so, without a Cloudflare account, is a quick way to experiment and try it out. However, be aware that these account-less Tunnels have no uptime guarantee, are subject to the Cloudflare Online Services Terms of Use (https://www.cloudflare.com/website-terms/).
2026-12-25T01:21:49Z INF Requesting new quick Tunnel on trycloudflare.com...
2026-12-25T01:21:53Z INF +--------------------------------------------------------------------------------------------+
2026-12-25T01:21:53Z INF |  Your quick Tunnel has been created! Visit it at (it may take some time to be reachable):  |
2026-12-25T01:21:53Z INF |  https://quiet-paper-lantern-seven.trycloudflare.com                                       |
2026-12-25T01:21:53Z INF +--------------------------------------------------------------------------------------------+
2026-12-25T01:21:53Z INF Settings: map[config:/tmp/share.yml ha-connections:1 no-autoupdate:true url:http://127.0.0.1:54934]
2026-12-25T01:21:53Z INF Starting metrics server on 127.0.0.1:20241/metrics
2026-12-25T01:21:53Z INF Registered tunnel connection connIndex=0 connection=0a0a0a0a-0000-4000-8000-000000000000 event=0 ip=198.51.100.7 location=sjc10 protocol=quic
2026-12-25T01:21:53Z INF |  Cloudflare API    api.cloudflare.com:443     PASS    API is reachable              |`
	// 2026.11 之前的版本说法不一样
	olderLimitedOutput = `2026-05-10T17:31:13Z ERR Error unmarshaling QuickTunnel response: error code: 1015
 error="invalid character 'e' looking for beginning of value" status_code="429 Too Many Requests"`
	limitedOutput = `2026-12-25T01:33:56Z INF Requesting new quick Tunnel on trycloudflare.com...
quick tunnel provisioning failed with status 429`
	offlineOutput = `2026-12-25T01:33:56Z INF Requesting new quick Tunnel on trycloudflare.com...
failed to request quick Tunnel: Post "https://api.trycloudflare.com/tunnel": dial tcp: lookup api.trycloudflare.com: no such host`
)

func followed(output string) *tunnel {
	built := &tunnel{connected: make(chan struct{}), exited: make(chan struct{})}
	built.follow(strings.NewReader(output))
	return built
}

func connected(built *tunnel) bool {
	select {
	case <-built.connected:
		return true
	default:
		return false
	}
}

func TestTunnelReadsAddressAndConnectionFromRealOutput(t *testing.T) {
	cases := map[string]struct {
		output, address, last string
		connected, limited    bool
	}{
		"开成了":    {output: openedOutput, address: "https://quiet-paper-lantern-seven.trycloudflare.com", connected: true, last: "API is reachable"},
		"还没连上":   {output: strings.Split(openedOutput, "Registered")[0], address: "https://quiet-paper-lantern-seven.trycloudflare.com", last: "INF "},
		"被限流":    {output: limitedOutput, limited: true, last: "status 429"},
		"老版本被限流": {output: olderLimitedOutput, limited: true, last: "429 Too Many Requests"},
		// 失败日志里的接口地址不是链接。
		"连不上网": {output: offlineOutput, last: "no such host"},
	}
	for name, want := range cases {
		tunnel := followed(want.output)
		got := tunnel.output()
		if got.address != want.address || connected(tunnel) != want.connected || got.limited != want.limited || !strings.Contains(got.lastLine, want.last) {
			t.Errorf("%s: %+v connected=%v", name, got, connected(tunnel))
		}
	}
}

func TestTunnelKeepsReadingPastOverlongLines(t *testing.T) {
	reader := strings.NewReader(strings.Repeat("x", 1<<20) + "\n" + openedOutput)
	(&tunnel{connected: make(chan struct{}), exited: make(chan struct{})}).follow(reader)
	if reader.Len() != 0 {
		t.Fatalf("还剩 %d 字节没读,cloudflared 会卡在写日志上", reader.Len())
	}
}

func TestTunnelPointsOnlyAtItsOwnOrigin(t *testing.T) {
	arguments := tunnelArguments("/tmp/share.yml", "http://127.0.0.1:54934")
	at := slices.Index(arguments, "--url")
	if at < 0 || arguments[at+1] != "http://127.0.0.1:54934" || strings.Count(strings.Join(arguments, " "), "http") != 1 {
		t.Fatalf("参数 = %q", arguments)
	}
}

// 用户给别的隧道设过的变量(令牌、地址、日志文件)都不能带进来。
func TestTunnelEnvironmentDropsEverythingItDoesNotNeed(t *testing.T) {
	given := map[string]string{"HOME": "/Users/me", "PATH": "/usr/bin", "TUNNEL_TOKEN": "secret", "TUNNEL_URL": "http://127.0.0.1:18080", "NO_AUTOUPDATE": "false", "OPENAI_API_KEY": "secret"}
	got := cleanEnvironment(func(name string) (string, bool) { value, set := given[name]; return value, set })
	if want := []string{"PATH=/usr/bin", "HOME=/Users/me"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("环境变量 = %q, 想要 %q", got, want)
	}
}

func TestUsualPlacesCoverTheCommonInstallers(t *testing.T) {
	env := func(name string) string {
		return map[string]string{"ProgramFiles": `C:\Program Files`, "ProgramFiles(x86)": `C:\Program Files (x86)`, "LOCALAPPDATA": `C:\Users\me\AppData\Local`}[name]
	}
	for goos, want := range map[string]string{
		"darwin":  "/opt/homebrew/bin/cloudflared",
		"linux":   "/usr/local/bin/cloudflared",
		"windows": filepath.Join(`C:\Program Files (x86)`, "cloudflared", "cloudflared"),
	} {
		if places := usualPlaces(goos, "/home/me", env); !slices.Contains(places, want) {
			t.Errorf("%s 没找 %s: %q", goos, want, places)
		}
	}
}
