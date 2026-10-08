// stream_terminal_line.go 判断事件流的一行是否带客户端协议的终止事件(逐行识别见 stream_terminal.go)。
package relay

import (
	"bytes"
	"encoding/json"
	"slices"
)

// chatDoneSentinel 是 chat 协议的结束哨兵;openai 的 SDK 对任何流都认它(见 openAIStreamEnds)。
const chatDoneSentinel = "[DONE]"

// terminalEvents 是各客户端协议的终止事件名(SSE event 名与 data 的 type 同值)。
// 两家的流式协议都定义了独立的 error 事件,上游发完它就结束本次响应。
var terminalEvents = map[streamFailureShape][]string{
	anthropicFailureFrame: {"message_stop", "error"},
	responsesFailureFrame: {"response.completed", "response.failed", "response.incomplete", "error"},
}

// lineKind 是 event 行或整帧 data 对「是否已收口」的贡献,越往后越强;一帧取其中最强的一种。
type lineKind int

const (
	lineOrdinary lineKind = iota
	// lineUndetermined:超长 data 的前缀里读不出类型,不知道它是不是终止事件。
	lineUndetermined
	lineTerminal
)

// addLine 把非空的一行计入当前帧:event 行当场判定;data 行只拼接,等整帧再判定——
// 上游把一个 JSON 拆成多行 data 时,单看某一行判不对;其余字段(id、retry、注释)不影响。
func (writer *terminalEventTracker) addLine(line []byte, truncated bool) {
	if name, ok := bytes.CutPrefix(line, []byte("event:")); ok {
		writer.event = max(writer.event, terminalKind(writer.isTerminal(string(bytes.TrimSpace(name)))))
	} else if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
		writer.appendData(value, truncated)
	}
}

// frameKind 判定当前帧:event 行里最强的一种与拼起来的 data 取强者。
func (writer *terminalEventTracker) frameKind() lineKind {
	if !writer.hasData {
		return writer.event
	}
	return max(writer.event, writer.classifyData(writer.data, writer.dataOverflow))
}

// classifyData 判断一帧拼起来的 data 是否是终止事件;truncated 表示 data 只是前缀。
func (writer *terminalEventTracker) classifyData(data []byte, truncated bool) lineKind {
	switch {
	case writer.shape == chatFailureFrame:
		return chatDataKind(data, truncated)
	case truncated:
		return writer.typedDataKind(data, lineUndetermined)
	case writer.shape == responsesFailureFrame && openAIStreamEnds(data):
		return lineTerminal
	case !writer.mentionsTerminal(data):
		return lineOrdinary
	}
	return writer.typedDataKind(data, lineOrdinary)
}

// typedDataKind 按 data 顶层的 type 判定;读不出 type 时返回 unread。
func (writer *terminalEventTracker) typedDataKind(data []byte, unread lineKind) lineKind {
	if name, found := topLevelType(data); found {
		return terminalKind(writer.isTerminal(name))
	}
	return unread
}

// openAIStreamEnds:openai-python 与 openai-node 对任何流都认的结束——data 为 [DONE],
// 或顶层带非 null 的 error(vLLM、LiteLLM、OpenRouter 流中报错的写法,SDK 读到即抛错)。
// 嵌套字段、增量文本里的同名字样不算。只用于 OpenAI 的两种形态:Anthropic 的 SDK 按 event 名分派,不认这两样。
func openAIStreamEnds(data []byte) bool {
	if string(data) == chatDoneSentinel {
		return true
	}
	if !bytes.Contains(data, []byte(`"error"`)) {
		return false
	}
	var chunk struct {
		Error json.RawMessage `json:"error"`
	}
	return json.Unmarshal(data, &chunk) == nil && jsonValueSet(chunk.Error)
}

// chatDataKind:除 openAIStreamEnds 之外,不发 [DONE] 的上游以 finish_reason 收尾——一个块里
// 全部 choice 都带非 null、非空串的 finish_reason 即算终止(之后还可能有 include_usage 的 usage 块)。
// finish_reason 写在 delta 之后,超长块的前缀里读不出来。
func chatDataKind(data []byte, truncated bool) lineKind {
	switch {
	case truncated:
		return lineUndetermined
	case openAIStreamEnds(data):
		return lineTerminal
	case !bytes.Contains(data, []byte(`"finish_reason"`)):
		return lineOrdinary
	}
	var chunk struct {
		Choices []chatChoice `json:"choices"`
	}
	if json.Unmarshal(data, &chunk) != nil {
		return lineOrdinary
	}
	return terminalKind(allChoicesFinished(chunk.Choices))
}

// chatChoice 只取 finish_reason;保留原始 JSON,不是字符串(非标准上游)也认。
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
