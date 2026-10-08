package reqdiag

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"syscall"
)

// ConnectCause 细分 connect_failed 的成因,供错误文案说明是哪一种连接失败。
type ConnectCause string

const (
	ConnectCauseNone    ConnectCause = ""
	ConnectCauseProxy   ConnectCause = "proxy"
	ConnectCauseDNS     ConnectCause = "dns"
	ConnectCauseRefused ConnectCause = "refused"
	ConnectCauseTLS     ConnectCause = "tls"
	ConnectCauseTimeout ConnectCause = "timeout"
	ConnectCauseOther   ConnectCause = "other"
)

// proxyConnectOp 是 net/http 把「连网络代理失败」包成 *net.OpError 时用的 Op(拨号、
// 与代理的 TLS 握手都算);里层仍是原始的拒连、DNS、超时错误,所以必须最先认。
const proxyConnectOp = "proxyconnect"

// ConnectCauseOf 判定连接层失败的成因;不是连接层错误时返回 ConnectCauseNone。
// 只用 errors.Is/As 判定类型,不做文本匹配。连不上的是网络代理时记 proxy,
// 不按里层错误记成上游拒连、域名解析失败等。
func ConnectCauseOf(err error) ConnectCause {
	if err == nil {
		return ConnectCauseNone
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == proxyConnectOp {
		return ConnectCauseProxy
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ConnectCauseDNS
	}
	if isTLSFailure(err) {
		return ConnectCauseTLS
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return ConnectCauseRefused
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ConnectCauseTimeout
	}
	if errors.As(err, &opErr) {
		return ConnectCauseOther
	}
	return ConnectCauseNone
}

func isTLSFailure(err error) bool {
	var verifyErr *tls.CertificateVerificationError
	var recordErr tls.RecordHeaderError
	var alertErr tls.AlertError
	var authorityErr x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	return errors.As(err, &verifyErr) || errors.As(err, &recordErr) || errors.As(err, &alertErr) ||
		errors.As(err, &authorityErr) || errors.As(err, &hostnameErr) || errors.As(err, &invalidErr)
}
