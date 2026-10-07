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
	ConnectCauseDNS     ConnectCause = "dns"
	ConnectCauseRefused ConnectCause = "refused"
	ConnectCauseTLS     ConnectCause = "tls"
	ConnectCauseTimeout ConnectCause = "timeout"
	ConnectCauseOther   ConnectCause = "other"
)

// ConnectCauseOf 判定连接层失败的成因;不是连接层错误时返回 ConnectCauseNone。
// 只用 errors.Is/As 判定类型,不做文本匹配。
func ConnectCauseOf(err error) ConnectCause {
	if err == nil {
		return ConnectCauseNone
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
	var opErr *net.OpError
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
