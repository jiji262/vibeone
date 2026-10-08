// stream_terminal_line.go 判断事件流的一行是否带客户端协议的终止事件(逐行识别见 stream_terminal.go)。
package relay

import (
	"bytes"
	"encoding/json"
	"slices"
)

// chatDoneSentinel 是 chat 流的结束哨兵。
const chatDoneSentinel = "[DONE]"

// terminalEvents 是各客户端协议的终止事件名(SSE event 名与 data 的 type 同值)。
// 两家的流式协议都定义了独立的 error 事件,上游发完它就结束本次响应。
var terminalEvents = map[streamFailureShape][]string{
	anthropicFailureFrame: {"message_stop", "error"},
	responsesFailureFrame: {"response.completed", "response.failed", "response.incomplete", "error"},
}

// lineKind 是一行对「是否已收口」的贡献,越往后越强;一帧取其中最强的一行。
type lineKind int

const (
	lineOrdinary lineKind = iota
	// lineUndetermined:超长 data 行的前缀里读不出类型,不知道它是不是终止事件。
	lineUndetermined
	lineTerminal
)

// classify 判断一行是否带终止事件;truncated 表示 line 只是超长行的前缀。
func (writer *terminalEventTracker) classify(line []byte, truncated bool) lineKind {
	if name, ok := bytes.CutPrefix(line, []byte("event:")); ok {
		return terminalKind(writer.isTerminal(string(bytes.TrimSpace(name))))
	}
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return lineOrdinary
	}
	data = bytes.TrimSpace(data)
	if writer.shape == chatFailureFrame {
		return chatDataKind(data, truncated)
	}
	if !truncated && !writer.mentionsTerminal(data) {
		return lineOrdinary
	}
	name, found := topLevelType(data)
	switch {
	case found:
		return terminalKind(writer.isTerminal(name))
	case truncated:
		return lineUndetermined
	}
	return lineOrdinary
}

// chatDataKind:chat 流以 [DONE] 收尾;不发 [DONE] 的上游以 finish_reason 收尾——一个块里
// 全部 choice 都带非空 finish_reason 即算终止(之后还可能有 include_usage 的 usage 块);
// 顶层带非 null 的 error 也算终止(vLLM、LiteLLM、OpenRouter 流中报错的写法,openai-python 读到即抛错)。
// finish_reason 写在 delta 之后,超长块的前缀里读不出来。
func chatDataKind(data []byte, truncated bool) lineKind {
	switch {
	case string(data) == chatDoneSentinel:
		return lineTerminal
	case truncated:
		return lineUndetermined
	case !bytes.Contains(data, []byte(`"finish_reason"`)) && !bytes.Contains(data, []byte(`"error"`)):
		return lineOrdinary
	}
	var chunk chatChunk
	if json.Unmarshal(data, &chunk) != nil {
		return lineOrdinary
	}
	return terminalKind(jsonValueSet(chunk.Error) || allChoicesFinished(chunk.Choices))
}

// chatChunk 只取判定收口用的字段;取值保留原始 JSON,finish_reason 不是字符串(非标准上游)也认。
type chatChunk struct {
	Error   json.RawMessage `json:"error"`
	Choices []chatChoice    `json:"choices"`
}

type chatChoice struct {
	FinishReason json.RawMessage `json:"finish_reason"`
}

// allChoicesFinished:至少一个 choice,且每个都带非 null、非空串的 finish_reason。
func allChoicesFinished(choices []chatChoice) bool {
	for _, choice := range choices {
		if !jsonValueSet(choice.FinishReason) || string(choice.FinishReason) == `""` {
			return false
		}
	}
	return len(choices) != 0
}

// jsonValueSet:字段出现且不是 null。
func jsonValueSet(raw json.RawMessage) bool {
	return len(raw) != 0 && string(raw) != "null"
}

func terminalKind(terminal bool) lineKind {
	if terminal {
		return lineTerminal
	}
	return lineOrdinary
}

// topLevelType 读 data 顶层对象的 "type" 字段,读到即停,所以 data 可以是超长行的前缀;
// found 为 false 表示给出的字节里读不出来(不是对象、没有该字段,或读到它之前就截断了)。
func topLevelType(data []byte) (name string, found bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return "", false
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return "", false
		}
		if key == "type" {
			value, err := decoder.Token()
			name, isString := value.(string)
			return name, err == nil && isString
		}
		if decoder.Decode(new(json.RawMessage)) != nil {
			return "", false
		}
	}
	return "", false
}

// mentionsTerminal 是解析 data 之前的廉价预筛:多数增量帧不含任何终止事件名。
func (writer *terminalEventTracker) mentionsTerminal(data []byte) bool {
	for _, name := range terminalEvents[writer.shape] {
		if bytes.Contains(data, []byte(name)) {
			return true
		}
	}
	return false
}

func (writer *terminalEventTracker) isTerminal(name string) bool {
	return slices.Contains(terminalEvents[writer.shape], name)
}
