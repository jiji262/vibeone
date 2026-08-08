package relay

import (
	"encoding/json"
	"fmt"
	"strings"
)

// chatToResponsesTranscoder 把上游 chat SSE 逐帧转译为 responses SSE 事件。
// 关键设计(修正 EasyAIConfig 三大缺陷,r3 §6):真流式逐帧转发不缓冲、
// 工具参数按片段转发 delta、call_id 透传上游原始值不重新生成。
type chatToResponsesTranscoder struct {
	write         func(eventType string, payload map[string]any) error
	markEffective func()

	started      bool
	finished     bool
	responseID   string
	model        string
	createdAt    any
	nextIndex    int
	textIndex    int // 文本 item 的 output_index;-1 表示未开
	textClosed   bool
	textBuilder  strings.Builder
	toolOrder    []int
	tools        map[int]*toolCallState
	usage        map[string]any
	finishReason string
}

// toolCallState 按 chat delta.tool_calls[].index 分桶累积参数片段。
type toolCallState struct {
	outputIndex int
	callID      string
	name        string
	arguments   strings.Builder
	closed      bool
}

func newChatToResponsesTranscoder(write func(eventType string, payload map[string]any) error, markEffective func()) *chatToResponsesTranscoder {
	if markEffective == nil {
		markEffective = func() {}
	}
	return &chatToResponsesTranscoder{
		write:         write,
		markEffective: markEffective,
		textIndex:     -1,
		tools:         map[int]*toolCallState{},
	}
}

// feed 处理一个 chat data 帧。无法解析的帧按容错跳过(与直通路径同等语义)。
func (transcoder *chatToResponsesTranscoder) feed(data []byte) error {
	var chunk map[string]any
	if err := json.Unmarshal(data, &chunk); err != nil {
		return nil
	}
	transcoder.ensureStarted(chunk)
	if errObj, ok := chunk["error"].(map[string]any); ok {
		return transcoder.failWithUpstreamError(errObj)
	}
	if usage, ok := chunk["usage"].(map[string]any); ok {
		transcoder.usage = responsesUsageFromChatUsage(usage)
	}
	choices, _ := chunk["choices"].([]any)
	if len(choices) == 0 {
		return nil
	}
	choice, _ := choices[0].(map[string]any)
	if choice == nil {
		return nil
	}
	if reason, ok := choice["finish_reason"].(string); ok && reason != "" {
		transcoder.finishReason = reason
	}
	delta, _ := choice["delta"].(map[string]any)
	if delta == nil {
		return nil
	}
	if text, ok := delta["content"].(string); ok && text != "" {
		if err := transcoder.emitTextDelta(text); err != nil {
			return err
		}
	}
	if toolCalls, ok := delta["tool_calls"].([]any); ok {
		return transcoder.emitToolCallDeltas(toolCalls)
	}
	return nil
}

// ensureStarted 首帧到达时发 response.created;id/model 从首帧透传。
func (transcoder *chatToResponsesTranscoder) ensureStarted(chunk map[string]any) {
	if transcoder.started {
		return
	}
	transcoder.started = true
	transcoder.responseID = responsesIDFromChat(chunk["id"])
	transcoder.model, _ = chunk["model"].(string)
	transcoder.createdAt = chatCreatedAt(chunk["created"])
	_ = transcoder.write("response.created", map[string]any{
		"type":     "response.created",
		"response": transcoder.responseSnapshot("in_progress", nil),
	})
}

func (transcoder *chatToResponsesTranscoder) responseSnapshot(status string, output []any) map[string]any {
	if output == nil {
		output = []any{}
	}
	snapshot := map[string]any{
		"id": transcoder.responseID, "object": "response",
		"created_at": transcoder.createdAt, "status": status,
		"model": transcoder.model, "output": output,
	}
	if transcoder.usage != nil && status != "in_progress" {
		snapshot["usage"] = transcoder.usage
	}
	return snapshot
}

func (transcoder *chatToResponsesTranscoder) textItemID() string {
	return fmt.Sprintf("msg_%d", transcoder.textIndex)
}

// emitTextDelta:首个文本增量先开 item + content part,之后逐帧转发 delta。
func (transcoder *chatToResponsesTranscoder) emitTextDelta(text string) error {
	if transcoder.textIndex < 0 {
		transcoder.textIndex = transcoder.nextIndex
		transcoder.nextIndex++
		if err := transcoder.write("response.output_item.added", map[string]any{
			"type": "response.output_item.added", "output_index": transcoder.textIndex,
			"item": map[string]any{
				"id": transcoder.textItemID(), "type": "message", "status": "in_progress",
				"role": "assistant", "content": []any{},
			},
		}); err != nil {
			return err
		}
		if err := transcoder.write("response.content_part.added", map[string]any{
			"type": "response.content_part.added", "item_id": transcoder.textItemID(),
			"output_index": transcoder.textIndex, "content_index": 0,
			"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
		}); err != nil {
			return err
		}
	}
	transcoder.textBuilder.WriteString(text)
	transcoder.markEffective()
	return transcoder.write("response.output_text.delta", map[string]any{
		"type": "response.output_text.delta", "item_id": transcoder.textItemID(),
		"output_index": transcoder.textIndex, "content_index": 0, "delta": text,
	})
}

// emitToolCallDeltas 处理 chat 的工具调用增量:首见 index 开 item,
// 参数片段原样转发为 delta(不等聚齐,r3 §3.3)。
func (transcoder *chatToResponsesTranscoder) emitToolCallDeltas(toolCalls []any) error {
	for _, raw := range toolCalls {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		index := intFromJSON(entry["index"])
		state, exists := transcoder.tools[index]
		if !exists {
			opened, err := transcoder.openToolCall(index, entry)
			if err != nil {
				return err
			}
			state = opened
		}
		function, _ := entry["function"].(map[string]any)
		if function == nil {
			continue
		}
		if name, ok := function["name"].(string); ok && name != "" && state.name == "" {
			state.name = name
		}
		fragment, _ := function["arguments"].(string)
		if fragment == "" {
			continue
		}
		state.arguments.WriteString(fragment)
		transcoder.markEffective()
		if err := transcoder.write("response.function_call_arguments.delta", map[string]any{
			"type":         "response.function_call_arguments.delta",
			"item_id":      fmt.Sprintf("fc_%d", state.outputIndex),
			"output_index": state.outputIndex, "delta": fragment,
		}); err != nil {
			return err
		}
	}
	return nil
}

// openToolCall 首见某 index:先闭合文本 item(responses 同刻只开一个 item),
// call_id 直接透传 chat 侧原始 id,缺失才合成兜底。
func (transcoder *chatToResponsesTranscoder) openToolCall(index int, entry map[string]any) (*toolCallState, error) {
	if err := transcoder.closeTextItem(); err != nil {
		return nil, err
	}
	callID, _ := entry["id"].(string)
	if callID == "" {
		callID = fmt.Sprintf("call_%d", index)
	}
	name := ""
	if function, ok := entry["function"].(map[string]any); ok {
		name, _ = function["name"].(string)
	}
	state := &toolCallState{outputIndex: transcoder.nextIndex, callID: callID, name: name}
	transcoder.nextIndex++
	transcoder.tools[index] = state
	transcoder.toolOrder = append(transcoder.toolOrder, index)
	return state, transcoder.write("response.output_item.added", map[string]any{
		"type": "response.output_item.added", "output_index": state.outputIndex,
		"item": map[string]any{
			"id": fmt.Sprintf("fc_%d", state.outputIndex), "type": "function_call",
			"status": "in_progress", "call_id": callID, "name": name, "arguments": "",
		},
	})
}

// closeTextItem 收口文本 item:done 三连(text/part/item)。
func (transcoder *chatToResponsesTranscoder) closeTextItem() error {
	if transcoder.textIndex < 0 || transcoder.textClosed {
		return nil
	}
	transcoder.textClosed = true
	fullText := transcoder.textBuilder.String()
	if err := transcoder.write("response.output_text.done", map[string]any{
		"type": "response.output_text.done", "item_id": transcoder.textItemID(),
		"output_index": transcoder.textIndex, "content_index": 0, "text": fullText,
	}); err != nil {
		return err
	}
	if err := transcoder.write("response.content_part.done", map[string]any{
		"type": "response.content_part.done", "item_id": transcoder.textItemID(),
		"output_index": transcoder.textIndex, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": fullText, "annotations": []any{}},
	}); err != nil {
		return err
	}
	return transcoder.write("response.output_item.done", map[string]any{
		"type": "response.output_item.done", "output_index": transcoder.textIndex,
		"item": transcoder.textItemSnapshot(fullText),
	})
}

func (transcoder *chatToResponsesTranscoder) textItemSnapshot(text string) map[string]any {
	return map[string]any{
		"id": transcoder.textItemID(), "type": "message", "status": "completed",
		"role":    "assistant",
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
	}
}

// closeToolCalls 收口全部工具调用 item:arguments.done + item.done。
func (transcoder *chatToResponsesTranscoder) closeToolCalls() error {
	for _, index := range transcoder.toolOrder {
		state := transcoder.tools[index]
		if state == nil || state.closed {
			continue
		}
		state.closed = true
		if err := transcoder.write("response.function_call_arguments.done", map[string]any{
			"type":         "response.function_call_arguments.done",
			"item_id":      fmt.Sprintf("fc_%d", state.outputIndex),
			"output_index": state.outputIndex, "arguments": state.arguments.String(),
		}); err != nil {
			return err
		}
		if err := transcoder.write("response.output_item.done", map[string]any{
			"type": "response.output_item.done", "output_index": state.outputIndex,
			"item": state.snapshot(),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (state *toolCallState) snapshot() map[string]any {
	return map[string]any{
		"id": fmt.Sprintf("fc_%d", state.outputIndex), "type": "function_call",
		"status": "completed", "call_id": state.callID, "name": state.name,
		"arguments": state.arguments.String(),
	}
}

func (transcoder *chatToResponsesTranscoder) aggregatedOutput() []any {
	output := make([]any, 0, 1+len(transcoder.toolOrder))
	if transcoder.textIndex >= 0 {
		output = append(output, transcoder.textItemSnapshot(transcoder.textBuilder.String()))
	}
	for _, index := range transcoder.toolOrder {
		if state := transcoder.tools[index]; state != nil {
			output = append(output, state.snapshot())
		}
	}
	return output
}

// finish 收口整条流:正常结束发 completed/incomplete;异常中断发 failed。
// HTTP 头早已发出无法改状态码,只能靠终止事件告知客户端(r3 §4.3)。
func (transcoder *chatToResponsesTranscoder) finish(streamErr error) {
	if transcoder.finished {
		return
	}
	transcoder.finished = true
	if !transcoder.started {
		transcoder.ensureStarted(map[string]any{})
	}
	if streamErr != nil {
		_ = transcoder.write("response.failed", map[string]any{
			"type": "response.failed", "response": transcoder.failedSnapshot(streamErr.Error()),
		})
		return
	}
	if err := transcoder.closeTextItem(); err != nil {
		return
	}
	if err := transcoder.closeToolCalls(); err != nil {
		return
	}
	eventType := "response.completed"
	snapshot := transcoder.responseSnapshot("completed", transcoder.aggregatedOutput())
	if transcoder.finishReason == "length" {
		eventType = "response.incomplete"
		snapshot["status"] = "incomplete"
		snapshot["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	snapshot["output_text"] = transcoder.textBuilder.String()
	_ = transcoder.write(eventType, map[string]any{"type": eventType, "response": snapshot})
}

// failWithUpstreamError 处理上游在流内夹带的 error 帧。
func (transcoder *chatToResponsesTranscoder) failWithUpstreamError(errObj map[string]any) error {
	transcoder.finished = true
	message, _ := errObj["message"].(string)
	_ = transcoder.write("response.failed", map[string]any{
		"type": "response.failed", "response": transcoder.failedSnapshot(message),
	})
	return fmt.Errorf("上游流内错误: %s", message)
}

func (transcoder *chatToResponsesTranscoder) failedSnapshot(message string) map[string]any {
	snapshot := transcoder.responseSnapshot("failed", transcoder.aggregatedOutput())
	snapshot["error"] = map[string]any{"type": "server_error", "message": message}
	return snapshot
}

func intFromJSON(value any) int {
	if number, ok := value.(float64); ok {
		return int(number)
	}
	return 0
}
