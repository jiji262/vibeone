package relay

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// 走网络代理时代理本身连不上(进程退出、端口写错),拒连的是本机代理而不是上游:
// 文案要指向代理,不能写成「对方拒绝连接」把用户引向渠道。分类仍是 connect_failed。
func TestForwardDeadProxyBlamesProxyNotUpstream(t *testing.T) {
	for _, scheme := range []string{"http", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			proxyURL, err := url.Parse(strings.Replace(closedUpstreamURL(t), "http", scheme, 1))
			if err != nil {
				t.Fatalf("parse proxy: %v", err)
			}
			host := bindClaudeFixture(t, "https://api.example.com")
			transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
			t.Cleanup(transport.CloseIdleConnections)
			host.upstream = &http.Client{Transport: transport}
			recorder := serveRelay(host, claudeMessagesRequest())
			assertSelfError(t, recorder, selfErrorExpect{http.StatusBadGateway, "connect_failed", "anthropic", "请求上游失败: "})
			message := decodeRelayError(t, recorder).Error.Message
			if !strings.HasPrefix(message, "VibeOne：连不上上游，网络代理连接失败（请求上游失败: ") {
				t.Fatalf("代理连不上应写明是代理: %q", message)
			}
		})
	}
}
