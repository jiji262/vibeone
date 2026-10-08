package relay

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// TestGuardDefaultObservesWithoutChangingResponses 是保守模式钉子:拦截默认关闭,
// 任何请求(含命中规则的)经 serverHandler 与直调 mux 得到逐字节相同的响应,且都到达上游。
func TestGuardDefaultObservesWithoutChangingResponses(t *testing.T) {
	cases := append(guardRuleCases(), guardCase{name: "CLI 形状", mutate: func(*http.Request) {}})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			harness := newGuardHarness(t, guardOptions{})
			viaGuard, direct := cliRequest(http.MethodPost, "/claude/v1/messages"), cliRequest(http.MethodPost, "/claude/v1/messages")
			tc.mutate(viaGuard)
			tc.mutate(direct)
			guarded := harness.serve(viaGuard)
			plain := httptest.NewRecorder()
			harness.host.mux.ServeHTTP(plain, direct)
			if harness.hits.Load() != 2 {
				t.Fatalf("默认只记录不拦截,两次都应到达上游: hits=%d", harness.hits.Load())
			}
			assertSameResponse(t, guarded, plain)
		})
	}
}

func assertSameResponse(t *testing.T, got, want *httptest.ResponseRecorder) {
	t.Helper()
	gotHeader, wantHeader := got.Header().Clone(), want.Header().Clone()
	gotHeader.Del("Date")
	wantHeader.Del("Date")
	if got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) || !reflect.DeepEqual(gotHeader, wantHeader) {
		t.Fatalf("响应与直调 mux 不一致:\n got=%d %#v %q\nwant=%d %#v %q",
			got.Code, gotHeader, got.Body.String(), want.Code, wantHeader, want.Body.String())
	}
}

// TestGuardPassesCLIShapedRequestsWhenEnabled 是旧行为钉子:即使开启拦截,
// Claude Code / Codex CLI 形状的请求(无 Origin、无 Sec-Fetch-*、JSON 或无正文、回环 Host)全部放行。
func TestGuardPassesCLIShapedRequestsWhenEnabled(t *testing.T) {
	cases := []struct {
		name, method, path, host string
		bind                     func(*testing.T, string) *Host
		noBody                   bool
	}{
		{name: "claude messages", method: http.MethodPost, path: "/claude/v1/messages", bind: bindClaudeFixture},
		{name: "claude count_tokens", method: http.MethodPost, path: "/claude/v1/messages/count_tokens", bind: bindClaudeFixture},
		{name: "claude models", method: http.MethodGet, path: "/claude/v1/models", bind: bindClaudeFixture, noBody: true},
		{name: "claude localhost Host", method: http.MethodPost, path: "/claude/v1/messages", host: "localhost:18081", bind: bindClaudeFixture},
		{name: "codex responses", method: http.MethodPost, path: "/codex/v1/responses", bind: codexBinder("/v1/responses")},
		{name: "codex 转换", method: http.MethodPost, path: "/codex/v1/responses", bind: codexBinder("/v1/chat/completions")},
		{name: "codex models", method: http.MethodGet, path: "/codex/v1/models", bind: codexBinder("/v1/responses"), noBody: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			harness := newGuardHarness(t, guardOptions{block: true, bind: tc.bind})
			request := cliRequest(tc.method, tc.path)
			if tc.noBody {
				request = httptest.NewRequest(tc.method, "http://"+guardListenAddr+tc.path, nil)
			}
			if tc.host != "" {
				request.Host = tc.host
			}
			if recorder := harness.serve(request); recorder.Code == http.StatusForbidden || harness.hits.Load() != 1 {
				t.Fatalf("CLI 形状请求应放行到上游: status=%d hits=%d body=%s", recorder.Code, harness.hits.Load(), recorder.Body.String())
			}
		})
	}
}

// TestWebSocketRelayThroughServerHandler:真实连接经 guard 仍能 Hijack 并双向转帧(开关两档都测)。
func TestWebSocketRelayThroughServerHandler(t *testing.T) {
	for _, block := range []bool{false, true} {
		upstreamFrames := make(chan []byte, 2)
		serverFrame, serverClose := plainWebSocketFrame(1, []byte("from-server")), plainWebSocketFrame(8, []byte{0x03, 0xe8})
		upstream := newWebSocketUpstream(t, serverFrame, serverClose, upstreamFrames)
		host, _ := observedClaudeHost(t, upstream.URL, 32)
		host.crossSiteBlockingOverride = block
		relayServer := httptest.NewServer(host.serverHandler(guardListenAddr))
		clientFrame := maskedWebSocketFrame(1, []byte("from-client"))
		connection := dialWebSocketRelay(t, relayServer.URL, clientFrame)
		reader := bufio.NewReader(connection)
		readUpgradeResponse(t, reader)
		if got, err := readRawWebSocketFrame(reader); err != nil || !bytes.Equal(got.raw, serverFrame) {
			t.Fatalf("block=%v server frame = %x err=%v", block, got.raw, err)
		}
		if got := <-upstreamFrames; !bytes.Equal(got, clientFrame) {
			t.Fatalf("block=%v upstream frame = %x", block, got)
		}
		_, _ = readRawWebSocketFrame(reader)
		_, _ = connection.Write(maskedWebSocketFrame(8, []byte{0x03, 0xe8}))
		<-upstreamFrames
		connection.Close()
		relayServer.Close()
		upstream.Close()
	}
}

// TestHostStartServesThroughGuard:Start 的监听入口经 guard;进程内健康检查仍直调 mux。
func TestHostStartServesThroughGuard(t *testing.T) {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	host.startAddrOverride = "127.0.0.1:0"
	host.crossSiteBlockingOverride = true
	if err := host.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = host.Stop(context.Background()) }()
	request, _ := http.NewRequest(http.MethodGet, host.BaseURL()+"/healthz", nil)
	request.Header.Set("Origin", "https://evil.example")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("监听入口应经 guard: status=%d", response.StatusCode)
	}
	response, err = http.Get(host.BaseURL() + "/healthz")
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("CLI 形状 healthz 应 200: %v", err)
	}
	response.Body.Close()
	if err := host.InProcessHealthCheck(); err != nil || !strings.HasPrefix(host.BaseURL(), "http://127.0.0.1:") {
		t.Fatalf("in-process health: %v base=%s", err, host.BaseURL())
	}
}
