package relay

import (
	"errors"
	"testing"
)

type capturedEvent struct {
	eventType string
	payload   map[string]any
}

func collectTranscoder() (*chatToResponsesTranscoder, *[]capturedEvent) {
	events := &[]capturedEvent{}
	transcoder := newChatToResponsesTranscoder(func(eventType string, payload map[string]any) error {
		*events = append(*events, capturedEvent{eventType: eventType, payload: payload})
		return nil
	}, nil)
	return transcoder, events
}

func eventTypes(events []capturedEvent) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event.eventType)
	}
	return types
}

func feedAll(t *testing.T, transcoder *chatToResponsesTranscoder, frames []string) {
	t.Helper()
	for _, frame := range frames {
		if err := transcoder.feed([]byte(frame)); err != nil {
			t.Fatalf("feed %q: %v", frame, err)
		}
	}
}

func TestTranscodeTextStream(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-1","model":"gpt-5.3","created":123,"choices":[{"delta":{"content":"He"}}]}`,
		`{"choices":[{"delta":{"content":"llo"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`,
	})
	transcoder.finish(nil)
	want := []string{
		"response.created", "response.output_item.added", "response.content_part.added",
		"response.output_text.delta", "response.output_text.delta",
		"response.output_text.done", "response.content_part.done", "response.output_item.done",
		"response.completed",
	}
	got := eventTypes(*events)
	if len(got) != len(want) {
		t.Fatalf("事件序列 = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("事件[%d] = %s, want %s(全序列 %v)", index, got[index], want[index], got)
		}
	}
	created := (*events)[0].payload["response"].(map[string]any)
	if created["id"] != "resp_chatcmpl-1" || created["status"] != "in_progress" {
		t.Fatalf("response.created 快照错误: %#v", created)
	}
	firstDelta := (*events)[3].payload
	if firstDelta["delta"] != "He" || firstDelta["content_index"] != 0 {
		t.Fatalf("文本增量错误: %#v", firstDelta)
	}
	completed := (*events)[8].payload["response"].(map[string]any)
	if completed["status"] != "completed" || completed["output_text"] != "Hello" {
		t.Fatalf("completed 快照错误: %#v", completed)
	}
	usage := completed["usage"].(map[string]any)
	if usage["input_tokens"] != float64(10) {
		t.Fatalf("usage 应随 completed 下发: %#v", usage)
	}
}

func TestTranscodeToolCallStream(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-2","model":"gpt-5.3","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_abc","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"sf\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	})
	transcoder.finish(nil)
	want := []string{
		"response.created", "response.output_item.added",
		"response.function_call_arguments.delta", "response.function_call_arguments.delta",
		"response.function_call_arguments.done", "response.output_item.done",
		"response.completed",
	}
	got := eventTypes(*events)
	if len(got) != len(want) {
		t.Fatalf("事件序列 = %v, want %v", got, want)
	}
	added := (*events)[1].payload["item"].(map[string]any)
	if added["call_id"] != "call_abc" || added["name"] != "get_weather" || added["status"] != "in_progress" {
		t.Fatalf("call_id 必须透传 chat 原始 id: %#v", added)
	}
	if (*events)[2].payload["delta"] != `{"city":` {
		t.Fatalf("参数增量必须逐片段转发: %#v", (*events)[2].payload)
	}
	done := (*events)[4].payload
	if done["arguments"] != `{"city":"sf"}` {
		t.Fatalf("参数聚合错误: %#v", done)
	}
	completedOutput := (*events)[6].payload["response"].(map[string]any)["output"].([]any)
	call := completedOutput[0].(map[string]any)
	if call["type"] != "function_call" || call["call_id"] != "call_abc" {
		t.Fatalf("completed 聚合体错误: %#v", call)
	}
}

func TestTranscodeLengthFinish(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-3","model":"gpt-5.3","choices":[{"delta":{"content":"部分"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"length"}]}`,
	})
	transcoder.finish(nil)
	last := (*events)[len(*events)-1]
	if last.eventType != "response.incomplete" {
		t.Fatalf("length 应收口为 incomplete: %s", last.eventType)
	}
	response := last.payload["response"].(map[string]any)
	details := response["incomplete_details"].(map[string]any)
	if response["status"] != "incomplete" || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete 快照错误: %#v", response)
	}
}

func TestTranscodeUpstreamErrorFrame(t *testing.T) {
	transcoder, events := collectTranscoder()
	err := transcoder.feed([]byte(`{"error":{"message":"boom","type":"server_error"}}`))
	if err == nil {
		t.Fatal("错误帧应终止转译")
	}
	last := (*events)[len(*events)-1]
	if last.eventType != "response.failed" {
		t.Fatalf("应发 response.failed: %v", eventTypes(*events))
	}
	response := last.payload["response"].(map[string]any)
	errorObj := response["error"].(map[string]any)
	if response["status"] != "failed" || errorObj["message"] != "boom" {
		t.Fatalf("failed 快照错误: %#v", response)
	}
}

// TestTranscodeTextToolTextInterleaving 复现 finding #3:文本-工具调用-文本
// 交错时,后段文本必须开一个全新 item,不能对已发过 output_item.done 的旧
// item_id 继续发 response.output_text.delta。
func TestTranscodeTextToolTextInterleaving(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-5","model":"gpt-5.3","choices":[{"delta":{"content":"before "}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"noop","arguments":""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]}}]}`,
		`{"choices":[{"delta":{"content":"after"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
	})
	transcoder.finish(nil)
	got := *events

	// 第一段文本必须先正常收口(output_item.done),证明它先于第二段被终结。
	firstDoneIdx := -1
	for i, e := range got {
		if e.eventType == "response.output_item.done" {
			item := e.payload["item"].(map[string]any)
			if item["type"] == "message" && item["id"] == "msg_0" {
				firstDoneIdx = i
				if item["content"].([]any)[0].(map[string]any)["text"] != "before " {
					t.Fatalf("msg_0 收口文本不对: %#v", item)
				}
				break
			}
		}
	}
	if firstDoneIdx < 0 {
		t.Fatalf("msg_0 应被正常收口: %v", eventTypes(got))
	}

	// 第二段文本("after")之后,不允许再出现引用 msg_0 的 output_text.delta——
	// 该 item 已经终态,继续对它发 delta 就是非法状态转移(修复前的 bug)。
	for i := firstDoneIdx + 1; i < len(got); i++ {
		e := got[i]
		if e.eventType == "response.output_text.delta" && e.payload["item_id"] == "msg_0" {
			t.Fatalf("事件[%d] 对已 done 的 msg_0 复用发送 delta: %#v", i, e.payload)
		}
	}

	// "after" 必须落在一个新开的 item(output_item.added→...→output_item.done)上,
	// 且该 item 的 output_index 必须晚于工具调用的 output_index(时序正确)。
	var secondAdded, secondDone map[string]any
	for _, e := range got {
		if e.eventType == "response.output_item.added" {
			item := e.payload["item"].(map[string]any)
			if item["type"] == "message" && item["id"] != "msg_0" {
				secondAdded = e.payload
			}
		}
		if e.eventType == "response.output_item.done" {
			item := e.payload["item"].(map[string]any)
			if item["type"] == "message" && item["id"] != "msg_0" {
				secondDone = e.payload
				if item["content"].([]any)[0].(map[string]any)["text"] != "after" {
					t.Fatalf("第二段文本内容不对: %#v", item)
				}
			}
		}
	}
	if secondAdded == nil || secondDone == nil {
		t.Fatalf("after 应作为独立 item 完整 added/done: %v", eventTypes(got))
	}
	if int(secondAdded["output_index"].(int)) <= 0 {
		t.Fatalf("第二段文本的 output_index 应晚于工具调用: %#v", secondAdded)
	}

	// response.completed 的最终快照必须按时间顺序还原三段内容(文本/工具/文本)。
	completed := got[len(got)-1]
	if completed.eventType != "response.completed" {
		t.Fatalf("末尾应是 response.completed: %s", completed.eventType)
	}
	response := completed.payload["response"].(map[string]any)
	if response["output_text"] != "before after" {
		t.Fatalf("output_text 便捷字段应拼接全部文本段: %#v", response["output_text"])
	}
	output := response["output"].([]any)
	if len(output) != 3 {
		t.Fatalf("聚合输出应含 3 个 item(文本/工具/文本): %#v", output)
	}
	if output[0].(map[string]any)["type"] != "message" || output[1].(map[string]any)["type"] != "function_call" ||
		output[2].(map[string]any)["type"] != "message" {
		t.Fatalf("聚合输出顺序不对: %#v", output)
	}
}

func TestTranscodeAbruptEOF(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-4","model":"gpt-5.3","choices":[{"delta":{"content":"半截"}}]}`,
	})
	transcoder.finish(errors.New("上游连接中断"))
	last := (*events)[len(*events)-1]
	if last.eventType != "response.failed" {
		t.Fatalf("流中断应发 response.failed: %v", eventTypes(*events))
	}
}
