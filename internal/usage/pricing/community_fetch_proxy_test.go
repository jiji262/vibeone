package pricing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"cursor/internal/netproxy"
)

// 联网清单写着「拉取社区价格表」受出站代理设置管辖:生产客户端来自 netproxy,手动代理必须生效。
func TestCommunityDownloadFollowsManualProxy(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		hits = append(hits, request.Method+" "+request.Host)
		mu.Unlock()
		writer.WriteHeader(http.StatusForbidden) // 不放行 CONNECT,不会真的连 GitHub
	}))
	t.Cleanup(proxy.Close)
	if err := netproxy.SetManualProxy(netproxy.Settings{Mode: netproxy.ModeManual, URL: proxy.URL}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = netproxy.SetManualProxy(netproxy.Settings{Mode: netproxy.ModeSystem}) })
	productionCommunityFetchAllowed.Store(true)
	t.Cleanup(func() { productionCommunityFetchAllowed.Store(false) })
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fetcher.download(context.Background(), ""); err == nil {
		t.Fatal("download error = nil, want the proxy's refusal")
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"CONNECT raw.githubusercontent.com:443"}; !reflect.DeepEqual(hits, want) {
		t.Fatalf("manual proxy hits = %q, want %q", hits, want)
	}
}
