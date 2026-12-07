package reqdiag

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"
)

type fakeStatusError struct{ status int }

func (err fakeStatusError) Error() string   { return fmt.Sprintf("adapter status=%d", err.status) }
func (err fakeStatusError) HTTPStatus() int { return err.status }

type fakeIdleError struct{}

func (fakeIdleError) Error() string     { return "provider stream idle timeout after 1s" }
func (fakeIdleError) IdleTimeout() bool { return true }

func TestClassifyErrorUsesTypesNotText(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	resetMidStream := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	timeoutMidStream := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	cases := []struct {
		name          string
		err           error
		streamStarted bool
		class         Class
		status        int
	}{
		{"成功", nil, false, ClassOK, 0},
		{"包裹的状态码错误", fmt.Errorf("注释: %w", fakeStatusError{429}), false, ClassRateLimited, 429},
		{"5xx", fakeStatusError{502}, true, ClassUpstreamError, 502},
		{"流内过载", fmt.Errorf("wrapped: %w", &UpstreamStreamError{Code: "server_is_overloaded", Err: errors.New("busy")}), true, ClassOverloaded, 0},
		{"流内过载类型", &UpstreamStreamError{Type: "service_unavailable_error"}, true, ClassOverloaded, 0},
		{"流内过载类型别名", &UpstreamStreamError{Type: "overloaded_error"}, true, ClassOverloaded, 0},
		{"流内额度不足", &UpstreamStreamError{Type: "usage_limit_reached"}, true, ClassRateLimited, 0},
		{"流内额度不足代码", &UpstreamStreamError{Code: "usage_limit_reached"}, true, ClassRateLimited, 0},
		{"流内配额不足类型", &UpstreamStreamError{Type: "insufficient_quota"}, true, ClassRateLimited, 0},
		{"流内配额不足代码", &UpstreamStreamError{Code: "insufficient_quota"}, true, ClassRateLimited, 0},
		{"流内限流", &UpstreamStreamError{Code: "rate_limit_exceeded"}, true, ClassRateLimited, 0},
		{"流内限流类型", &UpstreamStreamError{Type: "rate_limit_error"}, true, ClassRateLimited, 0},
		{"流内代码去空白", &UpstreamStreamError{Code: " server_is_overloaded "}, true, ClassOverloaded, 0},
		{"流内类型去空白", &UpstreamStreamError{Type: " rate_limit_error "}, true, ClassRateLimited, 0},
		{"流内过载代码优先", &UpstreamStreamError{Code: "server_is_overloaded", Type: "rate_limit_error"}, true, ClassOverloaded, 0},
		{"流内限流代码优先", &UpstreamStreamError{Code: "rate_limit_exceeded", Type: "overloaded_error"}, true, ClassRateLimited, 0},
		{"流内未知错误", &UpstreamStreamError{Type: "new_type", Code: "new_code", Err: errors.New("server_is_overloaded")}, true, ClassUpstreamError, 0},
		{"流内错误无首事件时间", &UpstreamStreamError{}, false, ClassUpstreamError, 0},
		{"空闲超时", fakeIdleError{}, true, ClassIdleTimeout, 0},
		{"客户端取消", fmt.Errorf("do: %w", context.Canceled), false, ClassClientCancelled, 0},
		{"拒连", fmt.Errorf("post: %w", refused), false, ClassConnectFailed, 0},
		{"开流后其他错误", errors.New("unexpected EOF"), true, ClassStreamInterrupted, 0},
		// 开流后读连接被重置/读超时是流中断,与 relay 的 ClassifyStreamRead 口径一致,不是连不上上游。
		{"开流后读连接被重置", fmt.Errorf("read stream: %w", resetMidStream), true, ClassStreamInterrupted, 0},
		{"开流后读超时", fmt.Errorf("read stream: %w", timeoutMidStream), true, ClassStreamInterrupted, 0},
		{"开流前读连接被重置", fmt.Errorf("read header: %w", resetMidStream), false, ClassConnectFailed, 0},
		{"开流后客户端取消", fmt.Errorf("read: %w", context.Canceled), true, ClassClientCancelled, 0},
		// 只认类型:文本里写着 status=503 也不能被当成上游 503。
		{"文本像状态码但没有类型", errors.New("openai adapter status=503 body=busy"), false, ClassUnknown, 0},
	}
	for _, tc := range cases {
		class, status := ClassifyError(tc.err, tc.streamStarted)
		if class != tc.class || status != tc.status {
			t.Fatalf("%s: got (%s,%d), want (%s,%d)", tc.name, class, status, tc.class, tc.status)
		}
	}
}

func TestDefaultOriginCoversClosedSet(t *testing.T) {
	want := map[Class]Origin{
		ClassOK: "", ClassClientCancelled: OriginClient,
		ClassRateLimited: OriginUpstream, ClassUpstreamError: OriginUpstream, ClassStreamInterrupted: OriginUpstream,
		ClassConnectFailed: OriginVibeOne, ClassIdleTimeout: OriginVibeOne, ClassRouteMissing: OriginVibeOne,
	}
	for class, origin := range want {
		if got := DefaultOrigin(class); got != origin {
			t.Fatalf("DefaultOrigin(%s) = %q, want %q", class, got, origin)
		}
	}
	for _, class := range Classes() {
		if class != ClassOK && DefaultOrigin(class) == "" {
			t.Fatalf("失败分类 %s 必须有来源", class)
		}
	}
}

func TestSummaryFailedExcludesOKAndClientCancel(t *testing.T) {
	for _, class := range Classes() {
		failed := Summary{Class: class}.Failed()
		expected := class != ClassOK && class != ClassClientCancelled
		if failed != expected {
			t.Fatalf("Failed() for %s = %v", class, failed)
		}
	}
}
