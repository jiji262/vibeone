package sharelink

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const (
	newHost    = "quiet-paper-lantern-seven.trycloudflare.com"
	newAddress = "https://" + newHost + "/k3v9"
)

// asked 是假外网收到的一次访问:连的是哪台机器、握手和请求里写的是哪个域名。
type asked struct{ dialed, serverName, host, path, method string }

// fakeInternet 让 probe 不管连谁都连到本机的一个 HTTPS 服务。
func fakeInternet(t *testing.T, answer http.HandlerFunc) (*http.Transport, func() []asked) {
	t.Helper()
	var dialed string
	var seen []asked
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen = append(seen, asked{dialed, request.TLS.ServerName, request.Host, request.URL.Path, request.Method})
		answer(writer, request)
	}))
	t.Cleanup(server.Close)
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // 假服务的证书不是新域名的
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialed = address
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}
	return transport, func() []asked { return seen }
}

func ours(writer http.ResponseWriter, _ *http.Request) { writer.Header().Set(readyHeader, "1") }

// 新域名生效之前不能去查它:这时只许连主域名,新域名只写在握手和请求里。
func TestProbeThroughThePublicHostNeverLooksUpTheNewName(t *testing.T) {
	transport, seen := fakeInternet(t, ours)
	if !probeWith(context.Background(), transport, newAddress, true) {
		t.Fatal("打到了自己的页面,应该算通")
	}
	want := asked{dialed: "trycloudflare.com:443", serverName: newHost, host: newHost, path: "/k3v9", method: http.MethodHead}
	if got := seen(); len(got) != 1 || got[0] != want {
		t.Fatalf("访问 = %+v, 想要 %+v", got, want)
	}
}

func TestProbeFinallyUsesTheAddressVisitorsUse(t *testing.T) {
	transport, seen := fakeInternet(t, ours)
	if !probeWith(context.Background(), transport, newAddress, false) {
		t.Fatal("打到了自己的页面,应该算通")
	}
	want := asked{dialed: newHost + ":443", serverName: newHost, host: newHost, path: "/k3v9", method: http.MethodHead}
	if got := seen(); len(got) != 1 || got[0] != want {
		t.Fatalf("访问 = %+v, 想要 %+v", got, want)
	}
}

func TestProbeCountsOnlyOurOwnPage(t *testing.T) {
	answers := map[string]http.HandlerFunc{
		"Cloudflare 的报错页": func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(530) },
		"别人的页面":           func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) },
		"带标记但不是成功": func(writer http.ResponseWriter, request *http.Request) {
			ours(writer, request)
			writer.WriteHeader(http.StatusNotFound)
		},
		"跳去别处": func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/elsewhere" {
				ours(writer, request)
				return
			}
			http.Redirect(writer, request, "https://"+newHost+"/elsewhere", http.StatusFound)
		},
	}
	for name, answer := range answers {
		transport, seen := fakeInternet(t, answer)
		if probeWith(context.Background(), transport, newAddress, true) || len(seen()) != 1 {
			t.Errorf("%s: 不该算通,也不该跟着跳转,访问了 %+v", name, seen())
		}
	}
	unreachable := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, net.ErrClosed }}
	if probeWith(context.Background(), unreachable, newAddress, false) {
		t.Error("连不上不能算通")
	}
}

func TestRetryWaitsBeforeEveryTryAndGivesUpOnTime(t *testing.T) {
	const every = 20 * time.Millisecond
	started, tries := time.Now(), 0
	if !retry(context.Background(), every, hangGuardForRetry, func(context.Context) bool { tries++; return tries == 3 }) {
		t.Fatal("第三次就成了")
	}
	if spent := time.Since(started); spent < 3*every {
		t.Fatalf("三次只用了 %v, 每次之前都该等 %v", spent, every)
	}
	if retry(context.Background(), time.Millisecond, 5*time.Millisecond, func(context.Context) bool { return false }) {
		t.Fatal("一直不成要放弃")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if retry(cancelled, time.Millisecond, hangGuardForRetry, func(context.Context) bool { t.Error("已经停了还在试"); return true }) {
		t.Fatal("停了不能算成")
	}
}

const hangGuardForRetry = 10 * time.Second
