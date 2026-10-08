package client

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// 端到端:经一个连不上的网络代理(http 与 socks5)发请求,测速摘要要指向代理,
// 不能写成「对方拒绝连接」把用户引向渠道。
func TestErrorSummaryBlamesDeadProxyNotUpstream(t *testing.T) {
	for _, scheme := range []string{"http", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			proxyURL, err := url.Parse(strings.Replace(closedLoopbackURL(t), "http", scheme, 1))
			if err != nil {
				t.Fatalf("parse proxy: %v", err)
			}
			transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
			t.Cleanup(transport.CloseIdleConnections)
			response, err := (&http.Client{Transport: transport}).Get("https://api.example.com/v1/models")
			if err == nil {
				response.Body.Close()
				t.Fatal("代理连不上时请求应失败")
			}
			const want = "测试失败 · 连不上上游 · 网络代理连接失败"
			if got := buildModelAdapterTestErrorSummary(err); got != want {
				t.Fatalf("summary = %q, want %q (raw %v)", got, want, err)
			}
		})
	}
}
