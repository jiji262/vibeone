// stream_json_body.go 判定非流式 JSON 正文是否已完整写给客户端(非流式补全、count_tokens 等)。
// 上游按 chunked 发完整个 JSON 后不干净断开时,与 main 一样正常结束;真正截断的才中断连接。
package relay

import (
	"mime"
	"net/http"
	"strings"
)

// plainJSON:响应是 JSON(application/json 或 +json 结尾)且没有压缩编码。
func plainJSON(header http.Header) bool {
	mediaType, _, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		return false
	}
	return (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")) && identityEncoding(header)
}

// jsonBodyTracker 只数括号与字符串边界,不校验语法:顶层对象或数组闭合(之后只有空白)即完整。
// 上游发的是合法 JSON 时,截断点之前顶层不可能闭合;顶层是标量或闭合后还有内容则判断不了。
type jsonBodyTracker struct {
	depth    int
	started  bool
	inString bool
	escaped  bool
	unknown  bool
}

func (tracker *jsonBodyTracker) scan(chunk []byte) {
	for _, char := range chunk {
		if tracker.unknown {
			return
		}
		tracker.step(char)
	}
}

func (tracker *jsonBodyTracker) step(char byte) {
	if tracker.inString {
		tracker.stepString(char)
		return
	}
	if isJSONSpace(char) {
		return
	}
	if tracker.depth == 0 && (tracker.started || (char != '{' && char != '[')) {
		tracker.unknown = true
		return
	}
	tracker.started = true
	switch char {
	case '{', '[':
		tracker.depth++
	case '}', ']':
		tracker.depth--
	case '"':
		tracker.inString = true
	}
}

func (tracker *jsonBodyTracker) stepString(char byte) {
	switch {
	case tracker.escaped:
		tracker.escaped = false
	case char == '\\':
		tracker.escaped = true
	case char == '"':
		tracker.inString = false
	}
}

func (tracker *jsonBodyTracker) verdict() bodyVerdict {
	switch {
	case tracker.unknown:
		return bodyUnknown
	case tracker.started && tracker.depth == 0:
		return bodyComplete
	}
	return bodyIncomplete
}

func isJSONSpace(char byte) bool {
	return char == ' ' || char == '\t' || char == '\n' || char == '\r'
}
