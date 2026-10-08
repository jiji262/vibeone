package netproxy

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// useDefaultSettings 改进程级 resolver 的设置,测试结束恢复成「跟随系统」。
func useDefaultSettings(t *testing.T, settings Settings) {
	t.Helper()
	if err := SetManualProxy(settings); err != nil {
		t.Fatalf("SetManualProxy(%+v): %v", settings, err)
	}
	t.Cleanup(func() {
		if err := SetManualProxy(Settings{Mode: ModeSystem}); err != nil {
			t.Errorf("restore system mode: %v", err)
		}
	})
}

func getBody(t *testing.T, client *http.Client, target string) string {
	t.Helper()
	response, err := client.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read %s: %v", target, err)
	}
	return string(body)
}

// 设置变化后,已建好的空闲连接要被关掉,下一次请求按新设置重新建连。
func TestSetManualProxyClosesIdleConnections(t *testing.T) {
	clearProxyEnv(t)
	stubSystemProxy(t, systemProxyConfig{Source: "macos"})
	useDefaultSettings(t, Settings{Mode: ModeSystem})

	var opened atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	server.Start()
	defer server.Close()

	client := NewHTTPClient(0)
	getBody(t, client, server.URL)
	getBody(t, client, server.URL)
	if opened.Load() != 1 {
		t.Fatalf("设置未变时应复用连接,实际建连 %d 次", opened.Load())
	}
	if err := SetManualProxy(Settings{Mode: ModeManual, URL: manualProxyURL}); err != nil {
		t.Fatalf("SetManualProxy: %v", err)
	}
	// 目标是回环地址,手动代理不接管它;这里只看连接池是否被清空。
	getBody(t, client, server.URL)
	if opened.Load() != 2 {
		t.Fatalf("设置变化后应关闭空闲连接重新建连,实际建连 %d 次", opened.Load())
	}
}

// HTTP 代理端到端:经 NewHTTPClient 发往非回环地址的请求到达手动代理。
func TestManualHTTPProxyCarriesRequests(t *testing.T) {
	clearProxyEnv(t)
	stubSystemProxy(t, systemProxyConfig{Source: "macos"})
	var seen atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.URL.String())
		_, _ = io.WriteString(w, "via-proxy")
	}))
	defer proxy.Close()
	useDefaultSettings(t, Settings{Mode: ModeManual, URL: proxy.URL})

	if body := getBody(t, NewHTTPClient(0), "http://upstream.test/v1/models"); body != "via-proxy" {
		t.Fatalf("请求没有经过手动代理: %q", body)
	}
	if got, _ := seen.Load().(string); got != "http://upstream.test/v1/models" {
		t.Fatalf("代理收到的目标不对: %q", got)
	}
}

// socks5 与 socks5h 端到端:Go 的 Transport 把域名原样交给代理解析(.test 在本机根本解析不了)。
func TestManualSOCKSProxyResolvesRemotely(t *testing.T) {
	for _, scheme := range []string{"socks5h", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			clearProxyEnv(t)
			stubSystemProxy(t, systemProxyConfig{Source: "macos"})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "upstream")
			}))
			defer upstream.Close()
			socks := startFakeSOCKS5(t, upstream.Listener.Addr().String())
			useDefaultSettings(t, Settings{Mode: ModeManual, URL: scheme + "://" + socks.addr})

			if body := getBody(t, NewHTTPClient(0), "http://upstream.test/ping"); body != "upstream" {
				t.Fatalf("经 %s 代理的响应不对: %q", scheme, body)
			}
			if got := socks.lastTarget(); got != "upstream.test:80" {
				t.Fatalf("%s 代理应收到域名目标,实际 %q", scheme, got)
			}
		})
	}
}

// fakeSOCKS5 是只支持「无认证 + CONNECT」的最小 SOCKS5 服务,把所有连接转到固定上游。
type fakeSOCKS5 struct {
	addr   string
	mu     sync.Mutex
	target string
}

func (server *fakeSOCKS5) lastTarget() string {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.target
}

func startFakeSOCKS5(t *testing.T, upstreamAddr string) *fakeSOCKS5 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	server := &fakeSOCKS5{addr: listener.Addr().String()}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn, upstreamAddr)
		}
	}()
	return server
}

func (server *fakeSOCKS5) serve(conn net.Conn, upstreamAddr string) {
	defer conn.Close()
	target, err := readSOCKS5Connect(conn)
	if err != nil {
		return
	}
	server.mu.Lock()
	server.target = target
	server.mu.Unlock()
	upstream, err := net.Dial("tcp", upstreamAddr)
	if err != nil {
		return
	}
	defer upstream.Close()
	if _, err := conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	go func() { _, _ = io.Copy(upstream, conn) }()
	_, _ = io.Copy(conn, upstream)
}

// readSOCKS5Connect 完成握手并返回 CONNECT 的「主机:端口」;域名目标原样返回。
func readSOCKS5Connect(conn net.Conn) (string, error) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(conn, make([]byte, header[1])); err != nil {
		return "", err
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return "", err
	}
	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil {
		return "", err
	}
	host, err := readSOCKS5Host(conn, request[3])
	if err != nil {
		return "", err
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(conn, port); err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port)))), nil
}

func readSOCKS5Host(conn net.Conn, addrType byte) (string, error) {
	const (
		addrIPv4   = 1
		addrDomain = 3
		ipv4Length = 4
		ipv6Length = 16
	)
	switch addrType {
	case addrIPv4:
		raw := make([]byte, ipv4Length)
		_, err := io.ReadFull(conn, raw)
		return net.IP(raw).String(), err
	case addrDomain:
		length := make([]byte, 1)
		if _, err := io.ReadFull(conn, length); err != nil {
			return "", err
		}
		raw := make([]byte, length[0])
		_, err := io.ReadFull(conn, raw)
		return string(raw), err
	default:
		raw := make([]byte, ipv6Length)
		_, err := io.ReadFull(conn, raw)
		return net.IP(raw).String(), err
	}
}
