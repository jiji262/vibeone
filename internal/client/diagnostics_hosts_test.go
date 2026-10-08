package client

import (
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/reqdiag"
)

// 只换完整的 host 名:不分大小写,端口、路径、括号、句点都算边界;紧挨字母、数字、- 或 _ 时
// 是另一个更长的名字,不换(notapi.secret-host.example 里换的是已知的 secret-host.example)。
// 长的先换,已知的 api.secret-host.example 不会被拆成「api.[host]」。
func TestDiagnosticHostMaskReplacesWholeHostNamesOnly(t *testing.T) {
	cfg := serverconfig.Config{Providers: []serverconfig.ProviderConfig{
		{BaseURL: "https://secret-host.example", ModelsURL: "catalog.models-host.example/v1/models"},
		{BaseURL: "https://user:pw@API.Secret-Host.Example:8443/v1"},
	}}
	failures := map[string][]reqdiag.Summary{reqdiag.ClientCodex: {{UpstreamHost: "[fd00::7]:8443"}}}
	mask := newDiagnosticHostMask(false, cfg, failures)
	cases := map[string]string{
		`Post "https://api.secret-host.example:8443/v1": EOF`:   `Post "https://[host]:8443/v1": EOF`,
		"lookup API.SECRET-HOST.EXAMPLE: no such host":          "lookup [host]: no such host",
		"x.api.secret-host.example and (secret-host.example).":  "x.[host] and ([host]).",
		"notapi.secret-host.example api.secret-host.example-2":  "notapi.[host] api.secret-host.example-2",
		"GET catalog.models-host.example/v1/models 中文 结尾":       "GET [host]/v1/models 中文 结尾",
		"dial tcp [fd00::7]:8443: connect: connection refused":  "dial tcp [[host]]:8443: connect: connection refused",
		"plain text without any configured address stays as is": "plain text without any configured address stays as is",
	}
	for input, want := range cases {
		if got := mask.mask(input); got != want {
			t.Errorf("mask(%q) = %q, want %q", input, got, want)
		}
	}
}

// 显示地址时不换;取不到 host 的空地址不进名单(空串会让查找在每个位置都命中)。
func TestDiagnosticHostMaskSkipsWhenShownOrEmpty(t *testing.T) {
	cfg := serverconfig.Config{Providers: []serverconfig.ProviderConfig{{BaseURL: "https://api.secret-host.example"}}}
	if got := newDiagnosticHostMask(true, cfg, nil).mask("api.secret-host.example"); got != "api.secret-host.example" {
		t.Fatalf("显示地址时不应替换: %q", got)
	}
	empty := serverconfig.Config{Providers: []serverconfig.ProviderConfig{{BaseURL: "", ModelsURL: "   "}}}
	failures := map[string][]reqdiag.Summary{reqdiag.ClientCursor: {{UpstreamHost: ""}}}
	if got := newDiagnosticHostMask(false, empty, failures).mask("a, b."); got != "a, b." {
		t.Fatalf("空地址不应参与替换: %q", got)
	}
}

// 本机回环与未指定地址(127.0.0.0/8、::1、localhost、0.0.0.0、::)不进名单:每台机器上都一样,遮住护不住任何隐私,
// 反而把监听地址和「本机模型服务连不上」这类最要紧的事实一起遮掉(127.0.0.1 上的 Ollama 很常见)。
func TestDiagnosticHostMaskKeepsLoopbackAddresses(t *testing.T) {
	cfg := serverconfig.Config{Providers: []serverconfig.ProviderConfig{
		{BaseURL: "http://127.0.0.1:11434/v1", ModelsURL: "http://LocalHost:11434/api/tags"},
		{BaseURL: "http://[::1]:8080/v1"},
		{BaseURL: "http://0.0.0.0:4000", ModelsURL: "http://[::]:4000/models"},
		{BaseURL: "https://api.secret-host.example/v1"},
	}}
	failures := map[string][]reqdiag.Summary{reqdiag.ClientCodex: {{UpstreamHost: "127.0.0.2:11434"}}}
	mask := newDiagnosticHostMask(false, cfg, failures)
	local := "relay listening on 127.0.0.1:18081; dial tcp 127.0.0.2:11434: refused; localhost [::1]:8080 0.0.0.0:4000 [::]:4000"
	if got := mask.mask(local); got != local {
		t.Errorf("本机地址不应被替换:\n got %q\nwant %q", got, local)
	}
	if got := mask.mask("lookup api.secret-host.example: no such host"); got != "lookup [host]: no such host" {
		t.Errorf("非本机的上游 host 照样替换: %q", got)
	}
}

// 隐藏地址只换上游 host,不换诊断信息自己写的标签与监听地址。渠道 host 是单段名(docker 里常见的 proxy、codex)
// 或本机回环时,[service] 的标签与监听地址、[config] 与 [recent failures] 的标签、app.log 里的本机地址都原样保留;
// 错误原文与日志里出现的上游 host 照样换成 [host]。
func TestDiagnosticReportKeepsOwnLabelsAndListenAddresses(t *testing.T) {
	fixture := newDiagnosticFixture(t)
	models := []serverconfig.ProviderModelConfig{{ModelID: "local-model", Enabled: true}}
	cfg := serverconfig.DefaultConfig()
	cfg.Providers = []serverconfig.ProviderConfig{
		{ID: "prov-ollama", DisplayName: "Ollama", Type: "openai", BaseURL: "http://127.0.0.1:11434/v1",
			APIKey: "ollama-local-key", Models: models},
		{ID: "prov-gateway", DisplayName: "Gateway", Type: "openai", BaseURL: "https://proxy/v1", ModelsURL: "http://codex:8080/models",
			APIKey: "gateway-local-key", Models: models},
	}
	fixture.service.backendHost = newDiagnosticBackendHost(t, t.TempDir(), cfg)
	fixture.service.lastError = `启动失败: Get "https://proxy/v1/models": EOF`
	writeDiagnosticLogLines(t, fixture.logsRoot, []string{
		"2026/10/08 12:00:00 [INFO] relay listening on 127.0.0.1:18081",
		"2026/10/08 12:00:01 [ERROR] dial tcp 127.0.0.1:11434: connect: connection refused",
		"2026/10/08 12:00:02 [ERROR] dial tcp: lookup proxy: no such host",
	})
	text := buildDiagnosticReport(t, fixture.service, DiagnosticReportOptions{}).Text

	wants := map[string][]string{
		"service": {"proxy: running=", "configured: proxy=127.0.0.1:18080 backend=127.0.0.1:18090 relay=127.0.0.1:18081",
			"outbound proxy: source=", `last_error="启动失败: Get \"https://[host]/v1/models\": EOF"`},
		"config":          {"- codex enabled="},
		"recent failures": {"codex: "},
		"app.log": {"relay listening on 127.0.0.1:18081", "dial tcp 127.0.0.1:11434: connect: connection refused",
			"lookup [host]: no such host"},
	}
	for section, lines := range wants {
		body := reportSection(t, text, section)
		for _, want := range lines {
			if !strings.Contains(body, want) {
				t.Errorf("[%s] 缺少 %q:\n%s", section, want, body)
			}
		}
	}
	if !strings.Contains(text, "hosts: "+diagnosticHostsHidden) {
		t.Errorf("页头说明不应被替换:\n%s", text)
	}
}

// 监听地址的标签不换,取值照样过名单:本机地址原样保留;监听在某个渠道所在的地址上时(同一台机器的局域网地址)
// 照样换成 [host],「已配置渠道的 host 在全文都换成 [host]」不因为收尾不再整行替换而落空。
func TestDiagnosticServiceMasksListenAddressesOnlyWhenProviderHost(t *testing.T) {
	cfg := serverconfig.Config{
		ProxyListenAddr: "127.0.0.1:18080", BackendListenAddr: "127.0.0.1:18090", RelayListenAddr: "192.168.7.20:18081",
		Providers: []serverconfig.ProviderConfig{{BaseURL: "http://192.168.7.20:1234/v1"}, {BaseURL: "https://proxy/v1"}},
	}
	builder := &diagnosticBuilder{redactor: reqdiag.NewRedactor(), hosts: newDiagnosticHostMask(false, cfg, nil)}
	builder.writeService(ProxyState{ProxyRunning: true, ProxyListenAddr: "127.0.0.1:18080",
		RelayRunning: true, RelayListenAddr: "192.168.7.20:18081"}, cfg)
	text := builder.redactedText()
	for _, want := range []string{"proxy: running=true listen=127.0.0.1:18080", "relay: running=true listen=[host]:18081",
		"configured: proxy=127.0.0.1:18080 backend=127.0.0.1:18090 relay=[host]:18081", "outbound proxy: source="} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "192.168.7.20") {
		t.Errorf("与渠道相同的监听地址应换成 [host]:\n%s", text)
	}
}
