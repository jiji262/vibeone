package reqdiag

import (
	"context"
	"errors"
	"time"
)

// 客户端标识:前两个与 serverconfig 的客户端 ID 同值,Cursor 走 forwarder 路径。
const (
	ClientClaudeCode = "claude-code"
	ClientCodex      = "codex"
	ClientCursor     = "cursor"
)

// Summary 是一次请求的诊断摘要。不含请求/响应正文与 URL query,Error 已脱敏并截断;
// 经 Recorder 记录后,外来字符串字段都已限长并清掉控制字符(见 boundedFields)。
type Summary struct {
	At           time.Time `json:"at"`
	Client       string    `json:"client"`
	Route        string    `json:"route,omitempty"`
	RequestID    string    `json:"requestId,omitempty"`
	Tier         string    `json:"tier,omitempty"`
	ProviderID   string    `json:"providerId,omitempty"`
	ChannelID    string    `json:"channelId,omitempty"`
	UpstreamHost string    `json:"upstreamHost,omitempty"`
	Model        string    `json:"model,omitempty"`
	Status       int       `json:"status,omitempty"`
	Class        Class     `json:"class"`
	Origin       Origin    `json:"origin,omitempty"`
	TTFBMs       int64     `json:"ttfbMs,omitempty"`
	TotalMs      int64     `json:"totalMs"`
	BytesOut     int64     `json:"bytesOut,omitempty"`
	Stream       bool      `json:"stream,omitempty"`
	Error        string    `json:"error,omitempty"`
	// UnknownPath 是 relay 清单外请求的「METHOD 路径模板」(ID 类段折叠成 {id});清单内为空。
	UnknownPath string `json:"unknownPath,omitempty"`
}

// boundedFields 对客户端或上游提供的字段限长并清控制字符;正常字段原样保留。
func (summary Summary) boundedFields() Summary {
	summary.Route = limitField(summary.Route)
	summary.RequestID = limitField(summary.RequestID)
	summary.Tier = limitField(summary.Tier)
	summary.ProviderID = limitField(summary.ProviderID)
	summary.ChannelID = limitField(summary.ChannelID)
	summary.UpstreamHost = limitField(summary.UpstreamHost)
	summary.Model = limitField(summary.Model)
	summary.UnknownPath = limitField(summary.UnknownPath)
	return summary
}

// Failed 判定是否算作失败:成功与客户端主动取消都不算。
func (summary Summary) Failed() bool {
	return summary.Class != ClassOK && summary.Class != ClassClientCancelled
}

// UpstreamStreamError preserves structured upstream error metadata without inventing an HTTP status.
type UpstreamStreamError struct {
	Type string
	Code string
	Err  error
}

func (err *UpstreamStreamError) Error() string {
	if err.Err == nil {
		return "upstream stream error"
	}
	return err.Err.Error()
}

func (err *UpstreamStreamError) Unwrap() error { return err.Err }

// httpStatusCarrier 由带上游状态码的错误类型实现(如 modeladapter 的 ProviderHTTPStatusError)。
type httpStatusCarrier interface{ HTTPStatus() int }

// idleTimeoutMarker 由空闲看门狗的超时错误类型实现。
type idleTimeoutMarker interface{ IdleTimeout() bool }

// ClassifyError 归类一次模型调用的终态错误,返回分类与上游状态码(没有时为 0)。
// 只用 errors.As/Is 判定类型,不做文本匹配;streamStarted 表示上游已开始回流,
// 此后的读重置/读超时是流中断而不是连接失败(与 relay 的 ClassifyStreamRead 一致)。
func ClassifyError(err error, streamStarted bool) (Class, int) {
	if err == nil {
		return ClassOK, 0
	}
	var statusErr httpStatusCarrier
	if errors.As(err, &statusErr) {
		return ClassifyHTTPStatus(statusErr.HTTPStatus()), statusErr.HTTPStatus()
	}
	var upstreamErr *UpstreamStreamError
	if errors.As(err, &upstreamErr) {
		return ClassifyUpstreamStreamError(upstreamErr.Type, upstreamErr.Code), 0
	}
	var idle idleTimeoutMarker
	switch {
	case errors.As(err, &idle) && idle.IdleTimeout():
		return ClassIdleTimeout, 0
	case errors.Is(err, context.Canceled):
		return ClassClientCancelled, 0
	case streamStarted:
		return ClassStreamInterrupted, 0
	case ConnectCauseOf(err) != ConnectCauseNone:
		return ClassConnectFailed, 0
	default:
		return ClassUnknown, 0
	}
}

// upstreamClasses 是按上游回应归类的分类;其余失败默认记为 VibeOne 侧。
var upstreamClasses = map[Class]bool{
	ClassAuthInvalid: true, ClassPermissionOrPolicy: true, ClassNotFound: true, ClassRequestInvalid: true,
	ClassBodyTooLarge: true, ClassRateLimited: true, ClassOverloaded: true, ClassUpstreamError: true,
	ClassStreamInterrupted: true,
}

// DefaultOrigin 返回分类的默认来源;调用点已知来源(如 relay 自造错误)时以调用点为准。
func DefaultOrigin(class Class) Origin {
	switch {
	case class == ClassOK:
		return ""
	case class == ClassClientCancelled:
		return OriginClient
	case upstreamClasses[class]:
		return OriginUpstream
	default:
		return OriginVibeOne
	}
}
