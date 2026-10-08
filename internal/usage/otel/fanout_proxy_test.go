package otel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"cursor/internal/netproxy"
	"cursor/internal/usage/realtime"
)

// 设置页与联网清单写着「转发到你原来配置的 OTel 导出地址」受出站代理设置管辖。
// 成立的前提:deliverHTTP 克隆的是 http.DefaultTransport,桌面进程启动时
// netproxy.InstallDefaultTransport 把它换成按应用内设置选路的 transport。
func TestFanoutForwardFollowsManualProxy(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		hits = append(hits, request.Method+" "+request.Host)
		mu.Unlock()
		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(proxy.Close)
	previous := http.DefaultTransport
	http.DefaultTransport = netproxy.NewTransport(nil) // 与 netproxy.InstallDefaultTransport 相同
	if err := netproxy.SetManualProxy(netproxy.Settings{Mode: netproxy.ModeManual, URL: proxy.URL}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		http.DefaultTransport = previous
		_ = netproxy.SetManualProxy(netproxy.Settings{Mode: netproxy.ModeSystem})
	})

	// 目标不能是本机地址:本机地址在手动模式下始终直连。
	record := realtime.FanoutRecord{Endpoint: "http://collector.example.invalid:4318/v1/logs", Body: []byte("{}")}
	if err := NewFanout(FanoutOptions{}).deliverHTTP(context.Background(), record); err != nil {
		t.Fatalf("deliverHTTP() error = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"POST collector.example.invalid:4318"}; !reflect.DeepEqual(hits, want) {
		t.Fatalf("manual proxy hits = %q, want %q", hits, want)
	}
}
