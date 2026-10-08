// stream_terminal.go 判定直通流读上游出错时,已写给客户端的正文是否完整。
// 已收口的正文之后上游怎么断开(不写 chunked 终止块、RST、空闲超时)都按正常结束处理;
// 能确认没收完的才算中途失败(见 stream_failure.go);识别不了的与 main 一样原样收尾。
package relay

import (
	"bytes"
	"net/http"
)

// maxTerminalLineBytes 是逐行识别时缓存的单行上限(与用量捕获的单帧上限同级),
// 一帧各 data 行拼起来的值也只缓存这么多。更长的只留前缀:OpenAI 与 Anthropic 都把 type
// 写在 data 的第一个字段,前缀里读得出;读不出的帧判为识别不了。
const maxTerminalLineBytes = 64 << 10

// bodyVerdict 是对「已写给客户端的正文是否完整」的判断。
type bodyVerdict int

const (
	// bodyUnknown:识别不了(压缩实体、既非 JSON 也非补全路径事件流、顶层不是单个对象或数组、
	// 终止帧没等到空行、超长行读不出是否终止)。
	bodyUnknown bodyVerdict = iota
	bodyIncomplete
	bodyComplete
)

// completionTracker 逐块看写给客户端的字节,给出正文是否完整的判断。
type completionTracker interface {
	scan(chunk []byte)
	verdict() bodyVerdict
}

// completionWriter 原样转发,把实际写出的字节交给 tracker;只观察不改写。
type completionWriter struct {
	http.ResponseWriter
	tracker completionTracker
}

// trackCompletion 按响应形态选判定方式:补全路径的未压缩事件流看终止事件,
// 未压缩的 JSON 看顶层值是否闭合;其余原样返回(nil 即 bodyUnknown)。
func trackCompletion(writer http.ResponseWriter, options forwardRequest) (http.ResponseWriter, *completionWriter) {
	header := options.writer.Header()
	var tracker completionTracker
	switch {
	case options.streamFailure != noFailureFrame && plainEventStream(header):
		tracker = &terminalEventTracker{shape: options.streamFailure}
	case plainJSON(header):
		tracker = &jsonBodyTracker{}
	default:
		return writer, nil
	}
	wrapped := &completionWriter{ResponseWriter: writer, tracker: tracker}
	return wrapped, wrapped
}

// verdict 给出判断;未跟踪(nil)时为 bodyUnknown。
func (writer *completionWriter) verdict() bodyVerdict {
	if writer == nil {
		return bodyUnknown
	}
	return writer.tracker.verdict()
}

func (writer *completionWriter) Write(body []byte) (int, error) {
	written, err := writer.ResponseWriter.Write(body)
	writer.tracker.scan(body[:written])
	return written, err
}

func (writer *completionWriter) Flush() {
	if flusher, ok := writer.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (writer *completionWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }

// terminalEventTracker 逐行看事件流:某一帧里出现终止事件,且该帧以空行收尾,即记为已收口。
// event 行逐行判定;data 行按 SSE 用 \n 拼成一份,整帧一起判定(见 frameKind)。
// 出现过读不出类型、也没有终止事件的帧之后,只要没收口就判为识别不了。
type terminalEventTracker struct {
	shape        streamFailureShape
	line         []byte
	overflow     bool
	afterCR      bool
	event        lineKind
	data         []byte
	hasData      bool
	dataOverflow bool
	undetermined bool
	completed    bool
}

// verdict:终止事件所在的帧还没等到空行(SSE 客户端不会派发它),或当前帧读不出类型,
// 都判断不了是否完整。
func (writer *terminalEventTracker) verdict() bodyVerdict {
	switch {
	case writer.completed:
		return bodyComplete
	case writer.undetermined || writer.frameKind() != lineOrdinary:
		return bodyUnknown
	}
	return bodyIncomplete
}

// scan 按 SSE 的行尾切行:\n、\r 或 \r\n(跨块切开的 \r\n 也只算一个行尾)。
// 超长行只缓存前 maxTerminalLineBytes 字节并记溢出。
func (writer *terminalEventTracker) scan(chunk []byte) {
	for len(chunk) != 0 {
		if writer.afterCR && chunk[0] == '\n' {
			chunk = chunk[1:]
		}
		writer.afterCR = false
		index := bytes.IndexAny(chunk, "\r\n")
		segment := chunk
		if index >= 0 {
			segment = chunk[:index]
		}
		if room := maxTerminalLineBytes - len(writer.line); len(segment) > room {
			writer.overflow = true
			segment = segment[:room]
		}
		writer.line = append(writer.line, segment...)
		if index < 0 {
			return
		}
		writer.afterCR = chunk[index] == '\r'
		writer.endLine()
		chunk = chunk[index+1:]
	}
}

// endLine 处理一整行:空行结束一帧,其余行按 addLine 计入当前帧。
func (writer *terminalEventTracker) endLine() {
	if len(writer.line) == 0 {
		writer.endFrame()
	} else {
		writer.addLine(writer.line, writer.overflow)
	}
	writer.line, writer.overflow = writer.line[:0], false
}

func (writer *terminalEventTracker) endFrame() {
	switch writer.frameKind() {
	case lineTerminal:
		writer.completed = true
	case lineUndetermined:
		writer.undetermined = true
	}
	writer.event, writer.data, writer.hasData, writer.dataOverflow = lineOrdinary, writer.data[:0], false, false
}

// appendData 把一行 data 的值拼进当前帧:与上一行之间补 \n(SSE 的拼法)。
// truncated 表示这一行只缓存了前缀,此后拼进来的不再是真实值的前缀,一律丢弃。
func (writer *terminalEventTracker) appendData(value []byte, truncated bool) {
	if writer.hasData {
		writer.appendBounded(dataLineSeparator)
	}
	writer.hasData = true
	writer.appendBounded(bytes.TrimSpace(value))
	writer.dataOverflow = writer.dataOverflow || truncated
}

// dataLineSeparator 是 SSE 拼接同一帧多行 data 时插入的分隔。
var dataLineSeparator = []byte{'\n'}

// appendBounded 只缓存前 maxTerminalLineBytes 字节,超出即记溢出。
func (writer *terminalEventTracker) appendBounded(part []byte) {
	if writer.dataOverflow {
		return
	}
	if room := maxTerminalLineBytes - len(writer.data); len(part) > room {
		writer.dataOverflow = true
		part = part[:room]
	}
	writer.data = append(writer.data, part...)
}
