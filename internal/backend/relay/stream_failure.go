// stream_failure.go 处置直通流在上游中途失败时的收尾:响应头早已按 200 发出,
// 若照常返回,net/http 会补上 chunked 终止块,客户端把被截断的回答当成完整回答。
// 中途失败时改为中断连接,客户端看到的是断流,保留它按断流自动重试的语义。
package relay

import (
	"net/http"

	"cursor/internal/reqdiag"
)

// abortDisposition 是中断客户端连接这一处置的说明,追加进摘要的错误文本。
const abortDisposition = "已中断与客户端的连接"

// unknownBodyDisposition 说明识别不了正文是否完整时的处置,追加进摘要的错误文本。
const unknownBodyDisposition = "无法判断响应是否完整，未中断连接"

// directStreamEnd 是直通流结束时的事实:上游状态码、streamCopy 的终态,
// 补帧开启时的尾部跟踪(未开启或非补全路径为 nil),以及正文完整性跟踪(识别不了时为 nil)。
type directStreamEnd struct {
	status  int
	outcome streamOutcome
	tail    *frameTailWriter
	body    *completionWriter
}

// finishDirectStream 记录直通流终态并处置中途失败。正常结束、正文已完整写给客户端
// (之后上游才读失败或空闲超时)、写回客户端失败、上游本就回了错误状态、客户端自己断开,
// 都原样返回(与改动前一致)。其余是上游中途失败(读错误或空闲超时):识别不了正文是否完整
// (压缩实体等)时也与改动前一致原样收尾,只在摘要里如实记下;能确认没收完时,能补终止错误帧
// 就补(默认关闭,见 stream_failure_frame.go),否则 panic(http.ErrAbortHandler) 让 net/http
// 断开连接、不写 chunked 终止块。看门狗超时也表现为 ctx 取消,由 ClassifyStreamRead 先认看门狗。
func finishDirectStream(options forwardRequest, end directStreamEnd) {
	verdict := end.body.verdict()
	if end.outcome.readErr != nil && verdict == bodyComplete {
		// 已收口:不记读错误,摘要按状态码归类(ok),与上游正常结束同一结局。
		return
	}
	reqCtxErr := options.request.Context().Err()
	diag := diagFromWriter(options.writer)
	diag.noteStream(end.outcome, reqCtxErr)
	class := reqdiag.ClassifyStreamRead(end.outcome.idle, reqCtxErr)
	if end.outcome.readErr == nil || end.status >= http.StatusBadRequest || class == reqdiag.ClassClientCancelled {
		return
	}
	if verdict == bodyUnknown {
		diag.noteStreamDisposition(unknownBodyDisposition)
		return
	}
	if emitFailureFrame(options, end.tail, class) {
		diag.noteStreamDisposition(failureFrameDisposition)
		return
	}
	diag.noteStreamDisposition(abortDisposition)
	panic(http.ErrAbortHandler)
}
