package relay

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"cursor/internal/reqdiag"
)

func TestGuardBlocksBrowserShapedRequestsWhenEnabled(t *testing.T) {
	for _, tc := range guardRuleCases() {
		t.Run(tc.name, func(t *testing.T) {
			harness := newGuardHarness(t, guardOptions{block: true})
			request := cliRequest(http.MethodPost, "/claude/v1/messages")
			tc.mutate(request)
			recorder := harness.serve(request)
			if !tc.block {
				if recorder.Code != http.StatusOK || harness.hits.Load() != 1 {
					t.Fatalf("应放行到上游: status=%d hits=%d body=%s", recorder.Code, harness.hits.Load(), recorder.Body.String())
				}
				return
			}
			if recorder.Code != http.StatusForbidden || harness.hits.Load() != 0 {
				t.Fatalf("应 403 且不转发: status=%d hits=%d", recorder.Code, harness.hits.Load())
			}
			body := recorder.Body.String()
			if !strings.Contains(body, "VibeOne：") || !strings.Contains(body, "已拒绝浏览器跨站请求") {
				t.Fatalf("拒绝原因应带 VibeOne 来源标记: %s", body)
			}
			if recorder.Header().Get(errorClassHeader) != string(reqdiag.ClassRequestRejected) ||
				recorder.Header().Get(errorOriginHeader) != string(reqdiag.OriginVibeOne) {
				t.Fatalf("应带自造错误的来源与分类头: %#v", recorder.Header())
			}
		})
	}
}

func TestGuardRejectionUsesClientErrorShapeAndSkipsHandler(t *testing.T) {
	cases := []struct {
		name, path, client string
		bind               func(*testing.T, string) *Host
		anthropic          bool
	}{
		{name: "claude", path: "/claude/v1/messages", client: reqdiag.ClientClaudeCode, bind: bindClaudeFixture, anthropic: true},
		{name: "codex", path: "/codex/v1/responses", client: reqdiag.ClientCodex, bind: codexBinder("/v1/responses")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			harness := newGuardHarness(t, guardOptions{block: true, bind: tc.bind})
			request := cliRequest(http.MethodPost, tc.path)
			request.Header.Set("Origin", "https://evil.example")
			recorder := harness.serve(request)
			var payload map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatalf("拒绝体应为 JSON: %v", err)
			}
			if _, isAnthropic := payload["type"]; isAnthropic != tc.anthropic || payload["error"] == nil {
				t.Fatalf("拒绝体应符合客户端协议形状: %#v", payload)
			}
			got := harness.diag.only(t)
			if got.Client != tc.client || got.Class != reqdiag.ClassRequestRejected || got.Status != http.StatusForbidden ||
				got.Origin != reqdiag.OriginVibeOne || got.ProviderID != "" {
				t.Fatalf("拒绝摘要不对(ProviderID 非空说明 handler 已执行): %#v", got)
			}
			if harness.host.LastRequestUnix(tc.client) != 0 {
				t.Fatal("被拒绝的请求不应计入客户端活跃度")
			}
		})
	}
}

// TestGuardBlocksWebSocketHandshakeBeforeLocalCodexAuth:带 Origin 的握手在路由解析前被拒,
// 本机 Codex 的 OAuth 不会被读取与注入;不带 Origin 的握手照常转发。
func TestGuardBlocksWebSocketHandshakeBeforeLocalCodexAuth(t *testing.T) {
	loginLocalCodexFixture(t)
	harness := newGuardHarness(t, guardOptions{block: true, bind: bindLocalCodexFixture})
	request := webSocketRequest("/codex/v1/responses")
	request.Header.Set("Origin", "https://evil.example")
	recorder := harness.serve(request)
	if recorder.Code != http.StatusForbidden || harness.hits.Load() != 0 {
		t.Fatalf("带 Origin 的握手应 403 且不转发: status=%d hits=%d", recorder.Code, harness.hits.Load())
	}
	if got := harness.diag.only(t); got.ProviderID != "" || got.UpstreamHost != "" {
		t.Fatalf("handler 不应执行(未解析路由、未注入凭据): %#v", got)
	}
	recorder = harness.serve(webSocketRequest("/codex/v1/responses"))
	if recorder.Code == http.StatusForbidden || harness.hits.Load() != 1 {
		t.Fatalf("无 Origin 的握手应照常转发: status=%d hits=%d", recorder.Code, harness.hits.Load())
	}
}

// TestGuardProtectsRoutesRegisteredLater 是 fail-closed 钉子:guard 包在根 Handler 上,
// 之后才挂到 mux 的路由同样受保护。
func TestGuardProtectsRoutesRegisteredLater(t *testing.T) {
	harness := newGuardHarness(t, guardOptions{block: true})
	probeHits := &atomic.Int32{}
	harness.host.mux.(*http.ServeMux).HandleFunc("/guard-probe/", func(w http.ResponseWriter, _ *http.Request) {
		probeHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	request := cliRequest(http.MethodPost, "/guard-probe/x")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	if recorder := harness.serve(request); recorder.Code != http.StatusForbidden || probeHits.Load() != 0 {
		t.Fatalf("新路由也应被拒: status=%d hits=%d", recorder.Code, probeHits.Load())
	}
	if recorder := harness.serve(cliRequest(http.MethodPost, "/guard-probe/x")); recorder.Code != http.StatusNoContent || probeHits.Load() != 1 {
		t.Fatalf("CLI 形状请求应放行: status=%d hits=%d", recorder.Code, probeHits.Load())
	}
	harness.diag.mu.Lock()
	defer harness.diag.mu.Unlock()
	if len(harness.diag.items) != 0 {
		t.Fatalf("非客户端路由的拒绝不记客户端摘要: %#v", harness.diag.items)
	}
}

func TestGuardSkipsHostRuleWhenListeningBeyondLoopback(t *testing.T) {
	harness := newGuardHarness(t, guardOptions{block: true, listenAddr: "0.0.0.0:18081"})
	request := cliRequest(http.MethodPost, "/claude/v1/messages")
	request.Host = "192.168.1.20:18081"
	if recorder := harness.serve(request); recorder.Code != http.StatusOK || harness.hits.Load() != 1 {
		t.Fatalf("非回环监听时不校验 Host: status=%d hits=%d", recorder.Code, harness.hits.Load())
	}
	request = cliRequest(http.MethodPost, "/claude/v1/messages")
	request.Header.Set("Origin", "https://evil.example")
	if recorder := harness.serve(request); recorder.Code != http.StatusForbidden {
		t.Fatalf("其余规则照常生效: status=%d", recorder.Code)
	}
	warnings := 0
	for _, line := range harness.logs.snapshot() {
		if strings.Contains(line, "非回环") {
			warnings++
		}
	}
	if warnings != 1 {
		t.Fatalf("非回环监听应恰好记一次警告: %#v", harness.logs.snapshot())
	}
}

func TestIsLoopbackListenAddr(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:18081": true, "127.0.0.1:0": true, "[::1]:18081": true, "localhost:18081": true,
		"0.0.0.0:18081": false, "[::]:18081": false, ":18081": false, "192.168.1.2:18081": false,
	}
	for addr, want := range cases {
		if got := isLoopbackListenAddr(addr); got != want {
			t.Fatalf("isLoopbackListenAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}

// TestGuardAllowedOriginSkipsOriginRules:allowedOrigins 按值精确放行,只免规则 b、c。
func TestGuardAllowedOriginSkipsOriginRules(t *testing.T) {
	allowedOrigins["https://desktop.example"] = struct{}{}
	t.Cleanup(func() { delete(allowedOrigins, "https://desktop.example") })
	harness := newGuardHarness(t, guardOptions{block: true})
	request := cliRequest(http.MethodPost, "/claude/v1/messages")
	request.Header.Set("Origin", "https://desktop.example")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	if recorder := harness.serve(request); recorder.Code != http.StatusOK || harness.hits.Load() != 1 {
		t.Fatalf("白名单 Origin 应放行: status=%d", recorder.Code)
	}
	request = cliRequest(http.MethodPost, "/claude/v1/messages")
	request.Header.Set("Origin", "https://desktop.example.evil")
	if recorder := harness.serve(request); recorder.Code != http.StatusForbidden {
		t.Fatalf("白名单只按值精确匹配: status=%d", recorder.Code)
	}
	request = cliRequest(http.MethodPost, "/claude/v1/messages")
	request.Header.Set("Origin", "https://desktop.example")
	request.Header.Set("Content-Type", "text/plain")
	if recorder := harness.serve(request); recorder.Code != http.StatusForbidden {
		t.Fatalf("白名单不免规则 d: status=%d", recorder.Code)
	}
}
