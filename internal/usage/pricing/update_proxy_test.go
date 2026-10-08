package pricing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"cursor/internal/netproxy"
)

// 设置页与联网清单写着「检查价格表」受出站代理设置管辖。成立的前提:生产不传 Client
// (internal/app/usage_agent_adapters.go),回落到 http.DefaultClient,而它的 transport
// 在桌面进程启动时被 netproxy.InstallDefaultTransport 换成按应用内设置选路的版本。
func TestDefaultClientCatalogCheckFollowsManualProxy(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		hits = append(hits, request.Method+" "+request.Host)
		mu.Unlock()
		writer.WriteHeader(http.StatusForbidden) // 不放行 CONNECT,请求在代理处结束,不会真的连 GitHub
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

	updater, err := NewUpdater(UpdateConfig{CatalogPath: oldCatalogPath(t), Timeout: 5 * time.Second, allowTestFilesystem: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updater.fetchManifest(context.Background()); err == nil {
		t.Fatal("fetchManifest() error = nil, want the proxy's refusal")
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"CONNECT api.github.com:443"}; !reflect.DeepEqual(hits, want) {
		t.Fatalf("manual proxy hits = %q, want %q", hits, want)
	}
}
