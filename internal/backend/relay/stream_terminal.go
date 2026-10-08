// stream_terminal.go 判定直通流读上游出错时,已写给客户端的正文是否完整。
// 已收口的正文之后上游怎么断开(不写 chunked 终止块、RST、空闲超时)都按正常结束处理;
// 能确认没收完的才算中途失败(见 stream_failure.go);识别不了的与 main 一样原样收尾。
package relay

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// maxTerminalLineBytes 是逐行识别时缓存的单行上限(与用量捕获的单帧上限同级);
// 更长的行不解析 data,只靠 event 行识别(OpenAI 与 Anthropic 都会发 event 行)。
const maxTerminalLineBytes = 64 << 10

// chatDoneSentinel 是 chat 流的结束哨兵。
const chatDoneSentinel = "[DONE]"

// terminalEvents 是各客户端协议的终止事件名(SSE event 名与 data 的 type 同值)。
var terminalEvents = map[streamFailureShape][]string{
	anthropicFailureFrame: {"message_stop", "error"},
	responsesFailureFrame: {"response.completed", "response.failed", "response.incomplete"},
}

// bodyVerdict 是对「已写给客户端的正文是否完整」的判断。
type bodyVerdict int

const (
	// bodyUnknown:识别不了(压缩实体、既非 JSON 也非补全路径事件流、顶层不是单个对象或数组)。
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
type terminalEventTracker struct {
	shape     streamFailureShape
	line      []byte
	overflow  bool
	pending   bool
	completed bool
}

func (writer *terminalEventTracker) verdict() bodyVerdict {
	if writer.completed {
		return bodyComplete
	}
	return bodyIncomplete
}

// scan 按 \n 切行;\r\n 的 \r 在 endLine 去掉。超长行只记溢出,不再缓存。
func (writer *terminalEventTracker) scan(chunk []byte) {
	for len(chunk) != 0 {
		index := bytes.IndexByte(chunk, '\n')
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
		writer.endLine()
		chunk = chunk[index+1:]
	}
}

// endLine 处理一整行:空行结束一帧,其余行看是否带终止事件。
func (writer *terminalEventTracker) endLine() {
	line := bytes.TrimSuffix(writer.line, []byte("\r"))
	switch {
	case len(line) == 0:
		writer.completed = writer.completed || writer.pending
		writer.pending = false
	case !writer.overflow && writer.terminalLine(string(line)):
		writer.pending = true
	}
	writer.line, writer.overflow = writer.line[:0], false
}

func (writer *terminalEventTracker) terminalLine(line string) bool {
	if name, ok := strings.CutPrefix(line, "event:"); ok {
		return writer.isTerminal(strings.TrimSpace(name))
	}
	data, ok := strings.CutPrefix(line, "data:")
	if !ok {
		return false
	}
	data = strings.TrimSpace(data)
	if writer.shape == chatFailureFrame {
		return data == chatDoneSentinel
	}
	var payload struct {
		Type string `json:"type"`
	}
	return writer.mentionsTerminal(data) && json.Unmarshal([]byte(data), &payload) == nil && writer.isTerminal(payload.Type)
}

// mentionsTerminal 是解析 data 之前的廉价预筛:多数增量帧不含任何终止事件名。
func (writer *terminalEventTracker) mentionsTerminal(data string) bool {
	for _, name := range terminalEvents[writer.shape] {
		if strings.Contains(data, name) {
			return true
		}
	}
	return false
}

func (writer *terminalEventTracker) isTerminal(name string) bool {
	return slices.Contains(terminalEvents[writer.shape], name)
}
