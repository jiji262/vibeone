package relay

import (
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

// chat 流以 [DONE] 或「一个块里全部 choice 都带非空 finish_reason」收口;超长块读不出 finish_reason。
func TestTerminalTrackerChatFinishReason(t *testing.T) {
	const chat = chatFailureFrame
	runTrackerCases(t, []trackerCase{
		{"finish_reason 块跨块写出", chat,
			[]string{chatDeltaFrame, `data: {"choices":[{"index":0,"finish_`, `reason":"stop"}]}`, "\n", "\n"}, bodyComplete},
		{"finish_reason 块没写完", chat, []string{`data: {"choices":[{"index":0,"finish_reason":"stop"}]}`}, bodyIncomplete},
		{"[DONE]", chat, []string{chatDeltaFrame, "data: [DONE]\n\n"}, bodyComplete},
		{"顶层 finish_reason 不算", chat, []string{`data: {"finish_reason":"stop","choices":[]}` + "\n\n"}, bodyIncomplete},
		{"finish_reason 不是字符串", chat, []string{`data: {"choices":[{"finish_reason":1}]}` + "\n\n"}, bodyIncomplete},
		{"超长块之后又有普通块", chat,
			[]string{`data: {"choices":[{"delta":{"content":"` + overflowPad + `"},"finish_reason":"stop"}]}` + "\n\n", chatDeltaFrame}, bodyUnknown},
	})
}
