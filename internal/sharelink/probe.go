package sharelink

import (
	"context"
	"crypto/tls"
	"net/http"
	"time"

	"cursor/internal/netproxy"
)

const (
	publicHost   = "trycloudflare.com"
	probeTimeout = 8 * time.Second
)

// probe 从外网打开一次 address,确实打到自己的分享页才算。
//
// 新域名生效之前去查它,路上的 DNS 缓存会把「不存在」记一分钟,这段时间里它就一直打不开
// (Cloudflare 自己的测试也按这个数等,见 cloudflared 的 TUN-11509)。
// throughPublicHost 为真时不查新域名:连的是主域名,只在请求里写明要新域名。但实测试得太早,
// 接下来半分多钟它都答 530(错误码 1016),所以同样不能一开始就试,见 defaultTiming。
func probe(ctx context.Context, address string, throughPublicHost bool) bool {
	return probeWith(ctx, &http.Transport{Proxy: netproxy.ProxyForRequest}, address, throughPublicHost)
}

func probeWith(ctx context.Context, transport *http.Transport, address string, throughPublicHost bool) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return false
	}
	defer transport.CloseIdleConnections()
	if throughPublicHost {
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{}
		}
		transport.TLSClientConfig.ServerName = request.URL.Hostname()
		request.Host = request.URL.Host
		request.URL.Host = publicHost
	}
	client := http.Client{
		Transport: transport, Timeout: probeTimeout,
		// 跟着跳转就会去查跳过去的域名,而且跳转本身就说明打到的不是自己的页面。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusOK && response.Header.Get(readyHeader) != ""
}

// pause 等一会儿;ctx 先结束时返回 false。
func pause(ctx context.Context, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
	return ctx.Err() == nil // 两边同时就绪时 select 随便挑一个,以 ctx 为准
}

// retry 每隔 every 试一次,成了返回 true;过了 limit 还没成返回 false。
func retry(ctx context.Context, every, limit time.Duration, try func(context.Context) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for pause(ctx, every) {
		if try(ctx) {
			return true
		}
	}
	return false
}

// inARow 把 try 包一层:连着成 times 次才算成,中间断一次就从头数。
func inARow(times int, try func(context.Context) bool) func(context.Context) bool {
	streak := 0
	return func(ctx context.Context) bool {
		streak++
		if !try(ctx) {
			streak = 0
		}
		return streak >= times
	}
}
