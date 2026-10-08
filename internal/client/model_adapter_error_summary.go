package client

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"cursor/internal/reqdiag"
)

// unreachableUpstreamLabel 是没拿到上游响应的连接失败在摘要里的写法。
const unreachableUpstreamLabel = "连不上上游"

// providerErrorLabelRuneLimit 是字符串 error 被当作「类型」时的长度上限:
// 类型通常是短标识,有的网关在这里放整句,截断后不挤掉后面的正文。
const providerErrorLabelRuneLimit = 64

// 合法 HTTP 状态码的范围,status= 后的值超出即当没取到。
const (
	minHTTPStatusCode = 100
	maxHTTPStatusCode = 599
)

// modelAdapterTestHTTPStatus 从错误文本的 status= 取上游 HTTP 状态码(与摘要里的「HTTP 4xx」同源),取不到返回 0。
func modelAdapterTestHTTPStatus(err error) int {
	if err == nil {
		return 0
	}
	status, convErr := strconv.Atoi(extractLabeledToken(err.Error(), "status="))
	if convErr != nil || status < minHTTPStatusCode || status > maxHTTPStatusCode {
		return 0
	}
	return status
}

// connectCauseLabels 与 relay 自造错误(relay/self_error.go 的 connectCauseHints)措辞一致,
// 由 TestConnectCauseLabelsMatchRelayHints 静态比对守护。
var connectCauseLabels = map[reqdiag.ConnectCause]string{
	reqdiag.ConnectCauseProxy:   "网络代理连接失败",
	reqdiag.ConnectCauseDNS:     "域名解析失败",
	reqdiag.ConnectCauseRefused: "对方拒绝连接",
	reqdiag.ConnectCauseTLS:     "TLS 握手失败",
	reqdiag.ConnectCauseTimeout: "连接超时",
}

// summarizeModelAdapterTransportFailure 只处理 http.Client.Do 返回的连接失败(错误链里有
// *url.Error、且无 status=)。上游回过响应头后读响应体中途的失败不经 *url.Error 包装,
// 不是「连不上」,不在此列。判据与 relay 共用 reqdiag,只认错误类型;识别不了返回空串,
// 由调用方落回原有摘要。测速的总 deadline 总是先于空闲看门狗到期,且看门狗错误没有类型,这里不判 idle。
// 已知取舍:reqdiag 不分 dial 与 read 阶段,已连上、等响应头时被 RST 的 read 错误也标「连不上上游」
// (与 relay 一致;上游正常关闭得到的 EOF 不是 *net.OpError,仍是「测试失败」)。要细分只能改 reqdiag。
func summarizeModelAdapterTransportFailure(err error, message string) string {
	var requestErr *url.Error
	if !errors.As(err, &requestErr) || extractLabeledToken(message, "status=") != "" {
		return ""
	}
	if reqdiag.ClassifyTransport(err, false, nil) != reqdiag.ClassConnectFailed {
		return ""
	}
	if hint := connectCauseLabels[reqdiag.ConnectCauseOf(err)]; hint != "" {
		return unreachableUpstreamLabel + " · " + hint
	}
	return unreachableUpstreamLabel
}

// providerErrorBody 是摘要能识别的错误体字段。按结构体解码,键名大小写不敏感,
// 与改造前一致;error 可能是对象也可能是字符串,先留原文再分别判断。
type providerErrorBody struct {
	Error            json.RawMessage `json:"error"`
	Message          looseString     `json:"message"`
	Detail           looseString     `json:"detail"`
	Msg              looseString     `json:"msg"`
	ErrorDescription looseString     `json:"error_description"`
	ErrorMsg         looseString     `json:"error_msg"`
}

// providerErrorObject 是 {"error":{...}} 的对象形态;没有 type 时用 code 顶上。
type providerErrorObject struct {
	Type    looseString `json:"type"`
	Code    looseString `json:"code"`
	Message looseString `json:"message"`
}

// fields 返回 (错误类型, 错误正文)。正文优先取 error 对象里的 message,
// 其次是顶层 message/detail/msg/error_description/error_msg;
// error 是字符串时:没有顶层正文就当正文,有顶层正文就当类型(OAuth、网关常见写法)。
func (body providerErrorBody) fields() (string, string) {
	flat := firstNonEmptyTrimmed(string(body.Message), string(body.Detail), string(body.Msg),
		string(body.ErrorDescription), string(body.ErrorMsg))
	var label looseString
	_ = json.Unmarshal(body.Error, &label)
	if label != "" {
		if flat == "" {
			return "", string(label)
		}
		return truncateRunes(string(label), providerErrorLabelRuneLimit), flat
	}
	var object providerErrorObject
	_ = json.Unmarshal(body.Error, &object)
	return firstNonEmptyTrimmed(string(object.Type), string(object.Code)),
		firstNonEmptyTrimmed(string(object.Message), flat)
}

// looseString 只接受 JSON 字符串,其他类型(数字、数组、对象、null)一律当空,不让整体解码失败。
type looseString string

func (value *looseString) UnmarshalJSON(data []byte) error {
	var text string
	if json.Unmarshal(data, &text) == nil {
		*value = looseString(strings.TrimSpace(text))
	}
	return nil
}
