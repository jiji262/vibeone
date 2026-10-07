package reqdiag

import (
	"context"
	"errors"
	"net/url"
	"testing"
)

func TestClassesIsClosedSetWithoutDuplicates(t *testing.T) {
	seen := map[Class]bool{}
	for _, class := range Classes() {
		if class == "" {
			t.Fatal("闭集里不得有空类名")
		}
		if seen[class] {
			t.Fatalf("闭集重复: %s", class)
		}
		seen[class] = true
	}
	for _, want := range []Class{ClassOK, ClassClientCancelled, ClassRouteMissing, ClassRequestRejected,
		ClassRequestInvalid, ClassBodyTooLarge, ClassConvertFailed, ClassAuthInvalid, ClassPermissionOrPolicy,
		ClassNotFound, ClassRateLimited, ClassOverloaded, ClassUpstreamError, ClassConnectFailed,
		ClassIdleTimeout, ClassStreamInterrupted, ClassInternal, ClassUnknown} {
		if !seen[want] {
			t.Fatalf("闭集缺少 %s", want)
		}
	}
	if got, want := len(Classes()), 18; got != want {
		t.Fatalf("闭集应恰好 %d 类,得到 %d", want, got)
	}
}

func TestClassesReturnsCopy(t *testing.T) {
	first := Classes()
	first[0] = "mutated"
	if Classes()[0] == "mutated" {
		t.Fatal("Classes 必须返回副本,调用方改动不得污染闭集")
	}
}

func TestClassifyHTTPStatus(t *testing.T) {
	cases := map[int]Class{
		0: ClassUnknown, 99: ClassUnknown, 600: ClassUnknown,
		101: ClassOK, 200: ClassOK, 204: ClassOK, 302: ClassOK,
		400: ClassRequestInvalid, 401: ClassAuthInvalid, 403: ClassPermissionOrPolicy,
		404: ClassNotFound, 408: ClassRequestInvalid, 413: ClassBodyTooLarge,
		422: ClassRequestInvalid, 429: ClassRateLimited, 499: ClassRequestInvalid,
		500: ClassUpstreamError, 502: ClassUpstreamError, 503: ClassOverloaded,
		504: ClassUpstreamError, 529: ClassOverloaded, 599: ClassUpstreamError,
	}
	for status, want := range cases {
		if got := ClassifyHTTPStatus(status); got != want {
			t.Errorf("ClassifyHTTPStatus(%d) = %s, want %s", status, got, want)
		}
	}
}

func TestClassifyHTTPStatusAlwaysInClosedSet(t *testing.T) {
	closed := map[Class]bool{}
	for _, class := range Classes() {
		closed[class] = true
	}
	for status := -1; status <= 1000; status++ {
		if class := ClassifyHTTPStatus(status); !closed[class] {
			t.Fatalf("状态码 %d 映射到闭集外的 %q", status, class)
		}
	}
}

func TestClassifyTransport(t *testing.T) {
	canceled := &url.Error{Op: "Post", URL: "https://upstream.test", Err: context.Canceled}
	cases := []struct {
		name      string
		err       error
		idleFired bool
		reqCtxErr error
		want      Class
	}{
		{"无错误", nil, false, nil, ClassOK},
		{"空闲超时优先于取消", canceled, true, context.Canceled, ClassIdleTimeout},
		{"空闲超时", canceled, true, nil, ClassIdleTimeout},
		{"客户端取消", canceled, false, context.Canceled, ClassClientCancelled},
		{"错误链里的取消", canceled, false, nil, ClassClientCancelled},
		{"客户端取消优先于连接失败", wrapURL(refusedError()), false, context.Canceled, ClassClientCancelled},
		{"DNS", wrapURL(dnsError()), false, nil, ClassConnectFailed},
		{"拒连", wrapURL(refusedError()), false, nil, ClassConnectFailed},
		{"证书", wrapURL(tlsVerifyError()), false, nil, ClassConnectFailed},
		{"拨号超时", wrapURL(timeoutError()), false, nil, ClassConnectFailed},
		{"未知错误", errors.New("boom"), false, nil, ClassUnknown},
		{"不做文本匹配", errors.New("dial tcp 127.0.0.1:1: connect: connection refused"), false, nil, ClassUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyTransport(tc.err, tc.idleFired, tc.reqCtxErr); got != tc.want {
				t.Fatalf("ClassifyTransport = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestClassifyStreamRead(t *testing.T) {
	cases := []struct {
		name      string
		idleFired bool
		reqCtxErr error
		want      Class
	}{
		{"空闲超时优先", true, context.Canceled, ClassIdleTimeout},
		{"客户端取消", false, context.Canceled, ClassClientCancelled},
		{"中途断开", false, nil, ClassStreamInterrupted},
	}
	for _, tc := range cases {
		if got := ClassifyStreamRead(tc.idleFired, tc.reqCtxErr); got != tc.want {
			t.Fatalf("%s: ClassifyStreamRead = %s, want %s", tc.name, got, tc.want)
		}
	}
}
