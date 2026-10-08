package reqdiag

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"syscall"
	"testing"
)

func wrapURL(err error) error {
	return &url.Error{Op: "Post", URL: "https://upstream.test/v1/messages", Err: err}
}

func dnsError() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "upstream.test", IsNotFound: true}}
}

func refusedError() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
}

func tlsVerifyError() error {
	return &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}
}

// proxyConnectError 是 net/http 连网络代理失败时的包装形态。
func proxyConnectError(err error) error {
	return &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
}

type fakeTimeout struct{}

func (fakeTimeout) Error() string   { return "i/o timeout" }
func (fakeTimeout) Timeout() bool   { return true }
func (fakeTimeout) Temporary() bool { return true }

func timeoutError() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: fakeTimeout{}}
}

func TestConnectCauseOf(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want ConnectCause
	}{
		{"DNS", wrapURL(dnsError()), ConnectCauseDNS},
		{"拒连", wrapURL(refusedError()), ConnectCauseRefused},
		{"证书校验", wrapURL(tlsVerifyError()), ConnectCauseTLS},
		{"x509 主机名", wrapURL(x509.HostnameError{}), ConnectCauseTLS},
		{"非 TLS 记录", wrapURL(tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}), ConnectCauseTLS},
		{"TLS 告警", wrapURL(&net.OpError{Op: "remote error", Err: tls.AlertError(40)}), ConnectCauseTLS},
		{"拨号超时", wrapURL(timeoutError()), ConnectCauseTimeout},
		{"代理拒连", wrapURL(proxyConnectError(refusedError())), ConnectCauseProxy},
		{"代理域名解析失败", wrapURL(proxyConnectError(dnsError())), ConnectCauseProxy},
		{"代理拨号超时", wrapURL(proxyConnectError(timeoutError())), ConnectCauseProxy},
		{"其他网络层错误", wrapURL(&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}), ConnectCauseOther},
		{"非网络错误", errors.New("boom"), ConnectCauseNone},
		{"空", nil, ConnectCauseNone},
		{"不做文本匹配", errors.New("lookup upstream.test: no such host"), ConnectCauseNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ConnectCauseOf(tc.err); got != tc.want {
				t.Fatalf("ConnectCauseOf = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestConnectCauseOfRealRefusedDial 用真实拨号的错误链守住判定,防止 Go 版本改变包装层次。
func TestConnectCauseOfRealRefusedDial(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	client := &http.Client{Transport: &http.Transport{}}
	_, err = client.Get("http://" + addr + "/")
	if err == nil {
		t.Fatal("已关闭的端口应拒连")
	}
	if got := ConnectCauseOf(err); got != ConnectCauseRefused {
		t.Fatalf("真实拒连应判为 refused,得到 %q: %v", got, err)
	}
	if got := ClassifyTransport(err, false, nil); got != ClassConnectFailed {
		t.Fatalf("真实拒连应判为 connect_failed,得到 %s", got)
	}
}

// TestConnectCauseOfRealDeadProxy 用真实的「代理连不上」错误链守住判定:拒连的是代理不是上游。
func TestConnectCauseOfRealDeadProxy(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	proxyURL := &url.URL{Scheme: "http", Host: listener.Addr().String()}
	_ = listener.Close()
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer transport.CloseIdleConnections()
	_, err = (&http.Client{Transport: transport}).Get("https://upstream.test/")
	if err == nil {
		t.Fatal("代理端口已关闭,请求应失败")
	}
	if got := ConnectCauseOf(err); got != ConnectCauseProxy {
		t.Fatalf("代理连不上应判为 proxy,得到 %q: %v", got, err)
	}
	if got := ClassifyTransport(err, false, nil); got != ClassConnectFailed {
		t.Fatalf("代理连不上仍是 connect_failed,得到 %s", got)
	}
}

// TestConnectCauseOfRealUntrustedCertificate 用真实 TLS 握手失败守住证书判定。
func TestConnectCauseOfRealUntrustedCertificate(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	client := &http.Client{Transport: &http.Transport{}}
	_, err := client.Get(server.URL)
	if err == nil {
		t.Fatal("不信任的证书应握手失败")
	}
	if got := ConnectCauseOf(err); got != ConnectCauseTLS {
		t.Fatalf("证书不受信应判为 tls,得到 %q: %v", got, err)
	}
}
