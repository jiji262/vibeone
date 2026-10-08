package relay

import (
	"bytes"
	"strings"
	"testing"
)

type trackerCase struct {
	name   string
	shape  streamFailureShape
	chunks []string
	want   bodyVerdict
}

func runTrackerCases(t *testing.T, cases []trackerCase) {
	t.Helper()
	for _, tc := range cases {
		tracker := &terminalEventTracker{shape: tc.shape}
		for _, chunk := range tc.chunks {
			tracker.scan([]byte(chunk))
		}
		if got := tracker.verdict(); got != tc.want {
			t.Errorf("%s: verdict=%d, want %d", tc.name, got, tc.want)
		}
	}
}

// 超长行只缓存前缀:能从前缀读出顶层 type 就照常判定,读不出来的帧判为识别不了;跨块切分不影响结论。
func TestTerminalTrackerOverflowedDataLine(t *testing.T) {
	const responses = responsesFailureFrame
	runTrackerCases(t, []trackerCase{
		{"超长 completed 跨块写出", responses,
			[]string{`data: {"type":"response.completed","r":"`, overflowPad, overflowPad, "\"}\n", "\n"}, bodyComplete},
		{"超长 completed、type 前面有短字段", responses,
			[]string{`data: {"sequence_number":7,"type":"response.completed","r":"` + overflowPad + "\"}\n\n"}, bodyComplete},
		{"超长 completed 还没写完", responses,
			[]string{`data: {"type":"response.completed","r":"` + overflowPad}, bodyIncomplete},
		{"超长非终止行", responses,
			[]string{`data: {"type":"response.output_text.done","text":"` + overflowPad + "\"}\n\n"}, bodyIncomplete},
		{"嵌套的 type 不算", responses,
			[]string{`data: {"item":{"type":"response.completed"}}` + "\n\n"}, bodyIncomplete},
		{"type 在缓存上限之外", responses,
			[]string{`data: {"r":"` + overflowPad + `","type":"response.completed"}` + "\n\n"}, bodyUnknown},
		{"读不出 type 的帧之后又有普通帧", responses,
			[]string{`data: {"r":"` + overflowPad + "\"}\n\n", `data: {"type":"response.output_text.delta"}` + "\n\n"}, bodyUnknown},
		{"读不出 type 的帧之后收口", responses,
			[]string{`data: {"r":"` + overflowPad + "\"}\n\n", `data: {"type":"response.completed"}` + "\n\n"}, bodyComplete},
		{"刚好不超长的行照常解析", responses,
			[]string{`data: {"type":"response.completed","r":"` + strings.Repeat("x", maxTerminalLineBytes-48) + "\"}\n\n"}, bodyComplete},
	})
}

// 行尾按 SSE 认 \n、\r 与 \r\n(\r\n 跨块切开仍是一个行尾);终止事件所在的帧没等到空行时
// SSE 客户端不会派发它,判断不了,与 main 一样收尾。
func TestTerminalTrackerLineEndingsAndUnfinishedFrame(t *testing.T) {
	const claude = anthropicFailureFrame
	runTrackerCases(t, []trackerCase{
		{"只用 CR", claude, []string{"event: message_stop\rdata: {}\r\r"}, bodyComplete},
		{"CRLF 跨块切开", claude, []string{"event: message_stop\r", "\ndata: {}\r", "\n\r", "\n"}, bodyComplete},
		{"LF 之后的 CR 是空行", claude, []string{"event: message_stop\ndata: {}\n\r"}, bodyComplete},
		{"CRLF 不算两个行尾", claude, []string{"event: message_stop\r\n", "data: {}\r\n"}, bodyUnknown},
		{"终止帧没有空行", claude, []string{"event: message_start\n\nevent: message_stop\ndata: {}\n"}, bodyUnknown},
		{"只写了终止 event 行", claude, []string{"event: message_stop\n"}, bodyUnknown},
		{"终止 event 行没写完", claude, []string{"event: message_start\n\nevent: message_st"}, bodyIncomplete},
		{"终止 data 行没写完", anthropicFailureFrame, []string{`data: {"type":"message_stop"}`}, bodyIncomplete},
	})
}

// chat 流以 [DONE]、「一个块里全部 choice 都带非空 finish_reason」或顶层非 null 的 error 收口;
// 超长块读不出 finish_reason。
func TestTerminalTrackerChatFinishReason(t *testing.T) {
	const chat = chatFailureFrame
	runTrackerCases(t, []trackerCase{
		{"finish_reason 块跨块写出", chat,
			[]string{chatDeltaFrame, `data: {"choices":[{"index":0,"finish_`, `reason":"stop"}]}`, "\n", "\n"}, bodyComplete},
		{"finish_reason 块没写完", chat, []string{`data: {"choices":[{"index":0,"finish_reason":"stop"}]}`}, bodyIncomplete},
		{"[DONE]", chat, []string{chatDeltaFrame, "data: [DONE]\n\n"}, bodyComplete},
		{"顶层 finish_reason 不算", chat, []string{`data: {"finish_reason":"stop","choices":[]}` + "\n\n"}, bodyIncomplete},
		{"finish_reason 不是字符串也算", chat, []string{`data: {"choices":[{"finish_reason":1}]}` + "\n\n"}, bodyComplete},
		{"顶层 error 块", chat, []string{chatDeltaFrame, `data: {"error":{"message":"x"}}` + "\n\n"}, bodyComplete},
		{"error 块里的 choice 还没结束", chat,
			[]string{`data: {"error":{"message":"x"},"choices":[{"index":0,"delta":{},"finish_reason":null}]}` + "\n\n"}, bodyComplete},
		{"error 为 null 不算", chat, []string{`data: {"error":null,"choices":[]}` + "\n\n"}, bodyIncomplete},
		{"嵌套的 error 不算", chat,
			[]string{`data: {"choices":[{"delta":{"error":{"message":"x"}},"finish_reason":null}]}` + "\n\n"}, bodyIncomplete},
		{"增量文本里的 error 不算", chat,
			[]string{`data: {"choices":[{"delta":{"content":"\"error\":{}"},"finish_reason":null}]}` + "\n\n"}, bodyIncomplete},
		{"超长块之后又有普通块", chat,
			[]string{`data: {"choices":[{"delta":{"content":"` + overflowPad + `"},"finish_reason":"stop"}]}` + "\n\n", chatDeltaFrame}, bodyUnknown},
	})
}

// openai-python 与 openai-node 对任何流都认 data: [DONE] 与顶层非 null 的 error 为结束,
// Responses 流同样按已收口处理;Claude 的 SDK 不认这两样。
func TestTerminalTrackerResponsesOpenAIEndMarkers(t *testing.T) {
	const responses = responsesFailureFrame
	runTrackerCases(t, []trackerCase{
		{"顶层 error 没有 type", responses, []string{`data: {"error":{"message":"x"}}` + "\n\n"}, bodyComplete},
		{"顶层 error 跟着非终止 type", responses,
			[]string{`data: {"type":"response.output_text.delta","error":{"message":"x"}}` + "\n\n"}, bodyComplete},
		{"[DONE]", responses, []string{`data: {"type":"response.created"}` + "\n\ndata: [DONE]\n\n"}, bodyComplete},
		{"error 为 null 不算", responses, []string{`data: {"type":"response.output_text.delta","error":null}` + "\n\n"}, bodyIncomplete},
		{"嵌套的 error 不算", responses,
			[]string{`data: {"type":"response.output_item.added","item":{"error":{"message":"x"}}}` + "\n\n"}, bodyIncomplete},
		{"增量文本是 error 不算", responses, []string{`data: {"type":"response.output_text.delta","delta":"error"}` + "\n\n"}, bodyIncomplete},
		{"claude 流不认顶层 error", anthropicFailureFrame, []string{`data: {"error":{"message":"x"}}` + "\n\n"}, bodyIncomplete},
		{"claude 流不认 [DONE]", anthropicFailureFrame, []string{"data: [DONE]\n\n"}, bodyIncomplete},
	})
}

// 一帧有多行 data 时按 SSE 用 \n 拼成一份再判定(Codex、openai 与 Anthropic 的 SDK 都这样解析):
// 单看某一行像不像终止事件都不算数;拼起来的 data 同样只缓存前 maxTerminalLineBytes 字节。
func TestTerminalTrackerMultiLineData(t *testing.T) {
	const responses, chat = responsesFailureFrame, chatFailureFrame
	manyLines := strings.Repeat(`data: "`+strings.Repeat("x", 1000)+"\",\n", 70)
	runTrackerCases(t, []trackerCase{
		{"responses 终止事件分成多行", responses,
			[]string{"data: {\ndata: \"type\":\"response.completed\",\ndata: \"response\":{}}\n\n"}, bodyComplete},
		{"多行跨块写出", responses,
			[]string{"data: {\n", "data: \"type\":\"response.comp", "leted\"}\r\n", "\r\n"}, bodyComplete},
		{"chat finish_reason 块分成多行", chat,
			[]string{chatDeltaFrame, "data: {\"choices\":[{\"index\":0,\"delta\":{},\ndata: \"finish_reason\":\"stop\"}]}\n\n"}, bodyComplete},
		{"chat 顶层 error 分成多行", chat, []string{"data: {\"error\":\ndata: {\"message\":\"x\"}}\n\n"}, bodyComplete},
		{"claude 只有 data 的 message_stop 分成多行", anthropicFailureFrame,
			[]string{"data: {\ndata: \"type\":\"message_stop\"}\n\n"}, bodyComplete},
		{"单看第二行像终止事件", responses,
			[]string{"data: {\"type\":\"response.output_text.delta\",\"delta\":\ndata: {\"type\":\"response.completed\"}}\n\n"}, bodyIncomplete},
		{"chat 单看第二行像结束块", chat,
			[]string{"data: {\"choices\":[{\"delta\":{\"content\":\ndata: {\"choices\":[{\"finish_reason\":\"stop\"}]}}}]}\n\n"}, bodyIncomplete},
		{"type 的取值被拆在两行之间", responses,
			[]string{"data: {\"type\":\"response.compl\ndata: eted\"}\n\n"}, bodyIncomplete},
		{"[DONE] 被拆成两行", chat, []string{chatDeltaFrame, "data: [\ndata: DONE]\n\n"}, bodyIncomplete},
		{"多行的非终止帧", responses,
			[]string{"data: {\ndata: \"type\":\"response.output_text.delta\",\ndata: \"delta\":\"hi\"}\n\n"}, bodyIncomplete},
		{"多行终止帧没有空行", responses, []string{"data: {\ndata: \"type\":\"response.completed\"}\n"}, bodyUnknown},
		{"多行帧停在写出 type 之前", responses, []string{"data: {\ndata: \"sequence_number\":1,\n"}, bodyIncomplete},
		{"合计超长、type 在首行", responses,
			[]string{"data: {\"type\":\"response.completed\",\"r\":[\n" + manyLines + "data: \"\"]}\n\n"}, bodyComplete},
		{"合计超长、type 在缓存上限之外", responses,
			[]string{"data: {\"r\":[\n" + manyLines + "data: \"\"],\"type\":\"response.completed\"}\n\n"}, bodyUnknown},
	})
}

// 拼接 data 的缓存有上限:多少行 data 都只留前 maxTerminalLineBytes 字节;某一行超长之后,
// 后面的行不再拼进来(否则缓存的就不是真实值的前缀)。
func TestTerminalTrackerFrameDataBounded(t *testing.T) {
	tracker := &terminalEventTracker{shape: responsesFailureFrame}
	line := []byte("data: " + strings.Repeat("x", 4096) + "\n")
	for range 64 {
		tracker.scan(line)
	}
	if got := len(tracker.data); got > maxTerminalLineBytes {
		t.Fatalf("拼接 data 缓存了 %d 字节,超过上限 %d", got, maxTerminalLineBytes)
	}
	tracker = &terminalEventTracker{shape: responsesFailureFrame}
	tracker.scan([]byte("data: {\"r\":\"" + overflowPad + "\ndata: tail\n"))
	if !tracker.dataOverflow || bytes.ContainsRune(tracker.data, '\n') {
		t.Fatalf("超长行之后的 data 行不应拼进缓存: overflow=%v tail=%q", tracker.dataOverflow, tracker.data[len(tracker.data)-8:])
	}
}
