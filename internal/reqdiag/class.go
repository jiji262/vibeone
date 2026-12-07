// Package reqdiag 是请求失败分类与错误来源的唯一定义:relay 自造错误的响应头、
// 诊断摘要与界面文案都引用这里的闭集,不得在别处另起一套。
package reqdiag

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Class 是请求结局的闭集分类。
type Class string

const (
	ClassOK                 Class = "ok"
	ClassClientCancelled    Class = "client_cancelled"
	ClassRouteMissing       Class = "route_missing"
	ClassRequestRejected    Class = "request_rejected"
	ClassRequestInvalid     Class = "request_invalid"
	ClassBodyTooLarge       Class = "body_too_large"
	ClassConvertFailed      Class = "convert_failed"
	ClassAuthInvalid        Class = "auth_invalid"
	ClassPermissionOrPolicy Class = "permission_or_policy"
	ClassNotFound           Class = "not_found"
	ClassRateLimited        Class = "rate_limited"
	ClassOverloaded         Class = "overloaded"
	ClassUpstreamError      Class = "upstream_error"
	ClassConnectFailed      Class = "connect_failed"
	ClassIdleTimeout        Class = "idle_timeout"
	ClassStreamInterrupted  Class = "stream_interrupted"
	ClassInternal           Class = "internal"
	ClassUnknown            Class = "unknown"
)

// Origin 标明错误由谁产生。
type Origin string

const (
	OriginUpstream Origin = "upstream"
	OriginVibeOne  Origin = "vibeone"
	OriginClient   Origin = "client"
)

var closedSet = []Class{
	ClassOK, ClassClientCancelled, ClassRouteMissing, ClassRequestRejected, ClassRequestInvalid,
	ClassBodyTooLarge, ClassConvertFailed, ClassAuthInvalid, ClassPermissionOrPolicy, ClassNotFound,
	ClassRateLimited, ClassOverloaded, ClassUpstreamError, ClassConnectFailed, ClassIdleTimeout,
	ClassStreamInterrupted, ClassInternal, ClassUnknown,
}

// Classes 返回闭集副本(顺序固定),供测试与界面映射逐项比对。
func Classes() []Class {
	return append([]Class(nil), closedSet...)
}

const (
	minHTTPStatus = 100
	maxHTTPStatus = 599
	// statusSiteOverloaded 是 Anthropic 过载时返回的非标准状态码。
	statusSiteOverloaded = 529
)

var statusClasses = map[int]Class{
	http.StatusUnauthorized:          ClassAuthInvalid,
	http.StatusForbidden:             ClassPermissionOrPolicy,
	http.StatusNotFound:              ClassNotFound,
	http.StatusRequestEntityTooLarge: ClassBodyTooLarge,
	http.StatusTooManyRequests:       ClassRateLimited,
	http.StatusServiceUnavailable:    ClassOverloaded,
	statusSiteOverloaded:             ClassOverloaded,
}

// ClassifyHTTPStatus 按上游 HTTP 状态码归类;非法状态码记为 unknown。
func ClassifyHTTPStatus(status int) Class {
	if status < minHTTPStatus || status > maxHTTPStatus {
		return ClassUnknown
	}
	if status < http.StatusBadRequest {
		return ClassOK
	}
	if class, ok := statusClasses[status]; ok {
		return class
	}
	if status < http.StatusInternalServerError {
		return ClassRequestInvalid
	}
	return ClassUpstreamError
}

// ClassifyUpstreamStreamError uses structured type/code values, never message text.
func ClassifyUpstreamStreamError(errorType string, code string) Class {
	switch strings.TrimSpace(code) {
	case "server_is_overloaded":
		return ClassOverloaded
	case "rate_limit_exceeded", "usage_limit_reached", "insufficient_quota":
		return ClassRateLimited
	}
	switch strings.TrimSpace(errorType) {
	case "service_unavailable_error", "overloaded_error":
		return ClassOverloaded
	case "rate_limit_error", "usage_limit_reached", "insufficient_quota":
		return ClassRateLimited
	default:
		return ClassUpstreamError
	}
}

// ClassifyTransport 归类拿到上游响应头之前的失败。idleFired 是调用点已知的
// 空闲看门狗事实,reqCtxErr 是客户端请求 ctx 的 Err();只用类型判定,不做文本匹配。
// 看门狗超时也表现为 ctx 取消,所以必须先查 idleFired。
func ClassifyTransport(err error, idleFired bool, reqCtxErr error) Class {
	switch {
	case err == nil && !idleFired:
		return ClassOK
	case idleFired:
		return ClassIdleTimeout
	case reqCtxErr != nil || errors.Is(err, context.Canceled):
		return ClassClientCancelled
	case ConnectCauseOf(err) != ConnectCauseNone:
		return ClassConnectFailed
	default:
		return ClassUnknown
	}
}

// ClassifyStreamRead 归类已拿到响应头后读响应体的失败。
func ClassifyStreamRead(idleFired bool, reqCtxErr error) Class {
	switch {
	case idleFired:
		return ClassIdleTimeout
	case reqCtxErr != nil:
		return ClassClientCancelled
	default:
		return ClassStreamInterrupted
	}
}
