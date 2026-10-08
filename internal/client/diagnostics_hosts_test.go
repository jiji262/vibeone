package client

import (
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
