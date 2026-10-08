package client

import (
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/netproxy"
	"cursor/internal/usage/otel"
)

// useNetworkSettingsFile 把设置文件指到临时目录,测试结束恢复路径并把进程级代理设置还原成跟随系统。
func useNetworkSettingsFile(t *testing.T, path string) {
	t.Helper()
	previous := networkSettingsFilePath
	networkSettingsFilePath = func() string { return path }
	t.Cleanup(func() {
		networkSettingsFilePath = previous
		if err := netproxy.SetManualProxy(netproxy.Settings{Mode: netproxy.ModeSystem}); err != nil {
			t.Errorf("restore system mode: %v", err)
		}
	})
}

func TestNetworkProxySettingsDefaultToSystem(t *testing.T) {
	useNetworkSettingsFile(t, filepath.Join(t.TempDir(), "network.json"))
	if got := (&ProxyService{}).GetNetworkProxySettings(); got != (NetworkProxySettings{Mode: netproxy.ModeSystem}) {
		t.Fatalf("默认应为跟随系统: %+v", got)
	}
}

func TestSetNetworkProxySettingsSavesAndApplies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "network.json")
	useNetworkSettingsFile(t, path)
	service := &ProxyService{}

	got, err := service.SetNetworkProxySettings(NetworkProxySettings{Mode: "manual", URL: " 127.0.0.1:7890 "})
	want := NetworkProxySettings{Mode: netproxy.ModeManual, URL: "http://127.0.0.1:7890"}
	if err != nil || got != want {
		t.Fatalf("保存手动代理: got %+v err %v", got, err)
	}
	if current := service.GetNetworkProxySettings(); current != want {
		t.Fatalf("内存设置应立即生效: %+v", current)
	}
	stored, found, err := netproxy.LoadSettingsFile(path)
	if err != nil || !found || stored != (netproxy.Settings{Mode: want.Mode, URL: want.URL}) {
		t.Fatalf("应写入 network.json: %+v %v %v", stored, found, err)
	}
	if state := service.GetState(); state.NetProxySource != "manual" || !state.NetProxyActive {
		t.Fatalf("状态应显示手动代理: source=%q active=%v", state.NetProxySource, state.NetProxyActive)
	}
}

// 旧行为钉子:手动代理设上再选回跟随系统,出站代理状态与从未设置过完全一致。
func TestSwitchingBackToSystemRestoresStatus(t *testing.T) {
	useNetworkSettingsFile(t, filepath.Join(t.TempDir(), "network.json"))
	service := &ProxyService{}
	before := netproxy.CurrentStatus()

	if _, err := service.SetNetworkProxySettings(NetworkProxySettings{Mode: "manual", URL: "http://10.0.0.9:7890"}); err != nil {
		t.Fatalf("set manual: %v", err)
	}
	if _, err := service.SetNetworkProxySettings(NetworkProxySettings{Mode: "system"}); err != nil {
		t.Fatalf("set system: %v", err)
	}
	if after := netproxy.CurrentStatus(); after != before {
		t.Fatalf("选回跟随系统后状态漂移:\n before %+v\n after  %+v", before, after)
	}
}

func TestSetNetworkProxySettingsRejectsWithoutWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.json")
	useNetworkSettingsFile(t, path)
	service := &ProxyService{}

	got, err := service.SetNetworkProxySettings(NetworkProxySettings{Mode: "manual", URL: "http://user:secret@10.0.0.9:7890"})
	if err == nil {
		t.Fatal("带账号密码的地址应被拒绝")
	}
	if strings.Contains(err.Error(), "secret") || got != (NetworkProxySettings{Mode: netproxy.ModeSystem}) {
		t.Fatalf("拒绝时应返回原设置且不回显凭据: %+v %v", got, err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("被拒绝的设置不应写盘: %v", statErr)
	}
}

// 写盘失败时不生效:内存与磁盘必须一致,下次启动才不会和界面上看到的不一样。
func TestSetNetworkProxySettingsKeepsStateWhenSaveFails(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	useNetworkSettingsFile(t, filepath.Join(blocker, "network.json"))
	service := &ProxyService{}

	if _, err := service.SetNetworkProxySettings(NetworkProxySettings{Mode: "manual", URL: "http://10.0.0.9:7890"}); err == nil {
		t.Fatal("写盘失败应报错")
	}
	if got := service.GetNetworkProxySettings(); got != (NetworkProxySettings{Mode: netproxy.ModeSystem}) {
		t.Fatalf("写盘失败时不应生效: %+v", got)
	}
}

// 防环路名单与各监听地址常量同源:新增或改动本机监听端口时这里会红。
func TestLoopGuardPortsMatchLocalListeners(t *testing.T) {
	addrs := []string{
		serverconfig.DefaultProxyListenAddr,
		serverconfig.DefaultRelayListenAddr,
		serverconfig.DefaultBackendListenAddr,
		otel.DefaultAddress,
	}
	ports := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatalf("split %q: %v", addr, err)
		}
		ports = append(ports, port)
	}
	sort.Strings(ports)
	if got := netproxy.LoopGuardPorts(); strings.Join(got, ",") != strings.Join(ports, ",") {
		t.Fatalf("防环路端口 %v 与本机监听端口 %v 不一致", got, ports)
	}
}
