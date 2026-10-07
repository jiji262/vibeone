package client

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// 国内厂商与网关常见的错误体:error 为字符串、顶层 message/detail/msg 等。
func TestErrorSummaryReadsFlatMessageShapes(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"error-string", `{"error":"invalid api key"}`, "测试失败 · HTTP 401 · invalid api key"},
		{"detail", `{"detail":"Model not supported"}`, "测试失败 · HTTP 401 · Model not supported"},
		{"msg-with-numeric-code", `{"msg":"余额不足","code":1001}`, "测试失败 · HTTP 401 · 余额不足"},
		{"error-description", `{"error_description":"Token expired"}`, "测试失败 · HTTP 401 · Token expired"},
		{"error-msg", `{"error_code":110,"error_msg":"Access token invalid"}`, "测试失败 · HTTP 401 · Access token invalid"},
		{"top-level-message", `{"message":"Too many requests"}`, "测试失败 · HTTP 401 · Too many requests"},
		{"error-object-code-without-type", `{"error":{"code":"1211","message":"模型不存在"}}`, "测试失败 · HTTP 401 · 1211 · 模型不存在"},
		{"error-string-with-description", `{"error":"invalid_grant","error_description":"Token expired"}`, "测试失败 · HTTP 401 · invalid_grant · Token expired"},
		{"error-string-with-message", `{"statusCode":401,"message":"Invalid token","error":"Unauthorized"}`, "测试失败 · HTTP 401 · Unauthorized · Invalid token"},
		{"error-object-without-message", `{"error":{"type":"auth_error"},"message":"bad key"}`, "测试失败 · HTTP 401 · auth_error · bad key"},
		{"non-string-fields-ignored", `{"error":{"type":7,"code":["x"],"message":"m"},"detail":[{"msg":"field required"}]}`, "测试失败 · HTTP 401 · m"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := errors.New("openai adapter status=401 body=" + tc.body)
			if got := buildModelAdapterTestErrorSummary(err); got != tc.want {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

// error 是长句、同时有顶层正文时,当作类型的那一段也要截断,不能整句塞进摘要。
func TestErrorSummaryTruncatesLongErrorStringLabel(t *testing.T) {
	label := strings.Repeat("长", providerErrorLabelRuneLimit+10)
	err := errors.New(`openai adapter status=403 body={"error":"` + label + `","message":"bad key"}`)
	want := "测试失败 · HTTP 403 · " + strings.Repeat("长", providerErrorLabelRuneLimit) + "… · bad key"
	if got := buildModelAdapterTestErrorSummary(err); got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}

// 拿到响应之前的连接失败标成「连不上上游」并说明成因,与 relay 自造错误同一套判据。
func TestErrorSummaryLabelsDNSAndRefusedAsUnreachable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"dns", dialURLError(&net.DNSError{Err: "no such host", Name: "api.example.test", IsNotFound: true}), "测试失败 · 连不上上游 · 域名解析失败"},
		{"refused", dialURLError(&os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}), "测试失败 · 连不上上游 · 对方拒绝连接"},
		{"tls", dialURLError(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), "测试失败 · 连不上上游 · TLS 握手失败"},
		{"dial-timeout", dialURLError(os.ErrDeadlineExceeded), "测试失败 · 连不上上游 · 连接超时"},
		{"other-dial", dialURLError(&os.SyscallError{Syscall: "connect", Err: syscall.ENETUNREACH}), "测试失败 · 连不上上游"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildModelAdapterTestErrorSummary(tc.err); got != tc.want {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

// 只认具体错误类型:文本里带 dial / no such host 的普通错误不能被误判成连不上。
func TestErrorSummaryKeepsPlainErrorsGeneric(t *testing.T) {
	for _, err := range []error{
		errors.New("dial tcp: lookup api.example.test: no such host"),
		errors.New("dial tcp 127.0.0.1:1: connect: connection refused"),
		errors.New("tls: failed to verify certificate"),
		fmt.Errorf("wrapped: %v", dialURLError(syscall.ECONNREFUSED)),
	} {
		if got := buildModelAdapterTestErrorSummary(err); got != "测试失败" {
			t.Fatalf("summary for %q = %q, want 测试失败", err.Error(), got)
		}
	}
}

// 带 status= 的错误已经拿到上游响应,即便错误链里有连接类错误也按状态码摘要。
func TestErrorSummaryPrefersStatusOverTransportType(t *testing.T) {
	err := fmt.Errorf("openai adapter status=502 body=%w", dialURLError(&net.DNSError{Err: "no such host", Name: "x"}))
	if got := buildModelAdapterTestErrorSummary(err); got != "测试失败 · HTTP 502" {
		t.Fatalf("summary = %q, want 测试失败 · HTTP 502", got)
	}
}

// 端到端:真实适配器连一个已关闭的回环端口,错误链要保留类型并标成「连不上上游」。
func TestModelAdapterTestLabelsRefusedLoopbackAsUnreachable(t *testing.T) {
	baseURL := closedLoopbackURL(t)
	for _, providerType := range []string{"openai", "anthropic"} {
		t.Run(providerType, func(t *testing.T) {
			result, err := (&ProxyService{}).runModelAdapterTest(loopbackTestAdapter(providerType, baseURL), "hash")
			if err == nil {
				t.Fatal("expected connection error")
			}
			want := "测试失败 · 连不上上游 · 对方拒绝连接"
			if result.SummaryText != want || result.Error != want {
				t.Fatalf("summary/error = %q / %q, want %q (raw %q)", result.SummaryText, result.Error, want, result.RawResponse)
			}
		})
	}
}

// closedLoopbackURL 返回一个刚释放的回环端口地址,连接会被立即拒绝。
func closedLoopbackURL(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return "http://" + address
}

// 读响应体中途的失败(上游已回过响应头)不经 *url.Error 包装,不是「连不上上游」,保持原有摘要。
func TestErrorSummaryKeepsBodyReadFailuresGeneric(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"read-reset", &net.OpError{Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}}},
		{"read-timeout", &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}},
		{"tls-record", tls.RecordHeaderError{Msg: "tls: first record does not look like a TLS handshake"}},
		{"tls-remote-alert", &net.OpError{Op: "remote error", Err: tls.AlertError(80)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildModelAdapterTestErrorSummary(tc.err); got != "测试失败" {
				t.Fatalf("summary = %q, want 测试失败", got)
			}
		})
	}
}

// 端到端:上游回了 200 SSE 后连接被 RST,两条适配器路径都不能标成「连不上上游」。
func TestModelAdapterTestKeepsMidStreamResetGeneric(t *testing.T) {
	baseURL := resetAfterHeadersURL(t)
	for _, providerType := range []string{"openai", "anthropic"} {
		t.Run(providerType, func(t *testing.T) {
			result, err := (&ProxyService{}).runModelAdapterTest(loopbackTestAdapter(providerType, baseURL), "hash")
			if err == nil {
				t.Fatal("expected stream error")
			}
			if result.SummaryText != "测试失败" || result.Error != "测试失败" {
				t.Fatalf("summary/error = %q / %q, want 测试失败 (raw %q)", result.SummaryText, result.Error, result.RawResponse)
			}
		})
	}
}

func loopbackTestAdapter(providerType string, baseURL string) serverconfig.ModelAdapterConfig {
	return serverconfig.ModelAdapterConfig{
		ID: "adapter-" + providerType, Type: providerType, BaseURL: baseURL,
		APIKey: "test-key", ModelID: "test-model", DisplayName: "test-model",
	}
}

// resetAfterHeadersURL 起一个上游:读完请求后回 200 SSE 响应头并 Flush,再以 RST 断开连接。
func resetAfterHeadersURL(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		if tcpConn, ok := conn.(*net.TCPConn); ok {
			_ = tcpConn.SetLinger(0)
		}
		_ = conn.Close()
	}))
	t.Cleanup(server.Close)
	return server.URL
}
