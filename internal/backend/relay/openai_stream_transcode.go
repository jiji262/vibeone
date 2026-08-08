package relay

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// chatToResponsesTranscoder 把上游 chat SSE 逐帧转译为 responses SSE 事件。
// 关键设计(修正 EasyAIConfig 三大缺陷,r3 §6):真流式逐帧转发不缓冲、
// 工具参数按片段转发 delta、call_id 透传上游原始值不重新生成。
type chatToResponsesTranscoder struct {
	write         func(eventType string, payload map[string]any) error
	markEffective func()

	started    bool
	finished   bool
	responseID string
	model      string
	createdAt  any
	nextIndex  int
	// currentText 是当前打开的文本 item;nil 表示未开或已被工具调用收口。
	// 文本-工具-文本交错时,收口后的旧 item 不得复用(item.done 是终态),
	// 必须在再次出现文本 delta 时开一个新 item(finding #3)。
	currentText *textSegmentState
	// textSegments 记录全部文本 item(含已收口的),按出现顺序追加,
	// 供 aggregatedOutput/aggregatedText 做最终聚合快照。
	textSegments []*textSegmentState
	toolOrder    []int
	tools        map[int]*toolCallState
	usage        map[string]any
	finishReason string
}

// textSegmentState 是一段连续文本对应的 responses message item。
type textSegmentState struct {
	outputIndex int
	builder     strings.Builder
	closed      bool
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

func textItemID(outputIndex int) string {
	return fmt.Sprintf("msg_%d", outputIndex)
}

// emitTextDelta:文本-工具-文本交错时,已收口的旧 item(currentText==nil)
// 不得复用,每次重新出现文本 delta 都要开一个新 item(新 output_index/新
// item_id),否则会对一个已发过 output_item.done 的 item 继续发 delta,
// 违反 responses API「item 一旦 done 即终态」的协议(finding #3)。
func (transcoder *chatToResponsesTranscoder) emitTextDelta(text string) error {
	if transcoder.currentText == nil {
		segment := &textSegmentState{outputIndex: transcoder.nextIndex}
		transcoder.nextIndex++
		transcoder.currentText = segment
		transcoder.textSegments = append(transcoder.textSegments, segment)
		if err := transcoder.write("response.output_item.added", map[string]any{
			"type": "response.output_item.added", "output_index": segment.outputIndex,
			"item": map[string]any{
				"id": textItemID(segment.outputIndex), "type": "message", "status": "in_progress",
				"role": "assistant", "content": []any{},
			},
		}); err != nil {
			return err
		}
		if err := transcoder.write("response.content_part.added", map[string]any{
			"type": "response.content_part.added", "item_id": textItemID(segment.outputIndex),
			"output_index": segment.outputIndex, "content_index": 0,
			"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
		}); err != nil {
			return err
		}
	}
	transcoder.currentText.builder.WriteString(text)
	transcoder.markEffective()
	return transcoder.write("response.output_text.delta", map[string]any{
		"type": "response.output_text.delta", "item_id": textItemID(transcoder.currentText.outputIndex),
		"output_index": transcoder.currentText.outputIndex, "content_index": 0, "delta": text,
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

// closeTextItem 收口当前打开的文本 item:done 三连(text/part/item)。
// 收口后 currentText 归零,后续文本 delta 会开一个全新 item(见 emitTextDelta)。
func (transcoder *chatToResponsesTranscoder) closeTextItem() error {
	segment := transcoder.currentText
	if segment == nil {
		return nil
	}
	transcoder.currentText = nil
	segment.closed = true
	fullText := segment.builder.String()
	if err := transcoder.write("response.output_text.done", map[string]any{
		"type": "response.output_text.done", "item_id": textItemID(segment.outputIndex),
		"output_index": segment.outputIndex, "content_index": 0, "text": fullText,
	}); err != nil {
		return err
	}
	if err := transcoder.write("response.content_part.done", map[string]any{
		"type": "response.content_part.done", "item_id": textItemID(segment.outputIndex),
		"output_index": segment.outputIndex, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": fullText, "annotations": []any{}},
	}); err != nil {
		return err
	}
	return transcoder.write("response.output_item.done", map[string]any{
		"type": "response.output_item.done", "output_index": segment.outputIndex,
		"item": textItemSnapshot(segment.outputIndex, fullText),
	})
}

func textItemSnapshot(outputIndex int, text string) map[string]any {
	return map[string]any{
		"id": textItemID(outputIndex), "type": "message", "status": "completed",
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

// aggregatedOutput 按 output_index 升序聚合全部文本 item 与工具调用 item,
// 还原文本-工具-文本交错场景下的真实先后顺序(finding #3)。
func (transcoder *chatToResponsesTranscoder) aggregatedOutput() []any {
	type indexedItem struct {
		index    int
		snapshot map[string]any
	}
	items := make([]indexedItem, 0, len(transcoder.textSegments)+len(transcoder.toolOrder))
	for _, segment := range transcoder.textSegments {
		items = append(items, indexedItem{
			index:    segment.outputIndex,
			snapshot: textItemSnapshot(segment.outputIndex, segment.builder.String()),
		})
	}
	for _, index := range transcoder.toolOrder {
		if state := transcoder.tools[index]; state != nil {
			items = append(items, indexedItem{index: state.outputIndex, snapshot: state.snapshot()})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].index < items[j].index })
	output := make([]any, 0, len(items))
	for _, item := range items {
		output = append(output, item.snapshot)
	}
	return output
}

// aggregatedText 拼接全部文本 item 的内容,供 response.completed 快照的
// output_text 便捷字段使用。
func (transcoder *chatToResponsesTranscoder) aggregatedText() string {
	var builder strings.Builder
	for _, segment := range transcoder.textSegments {
		builder.WriteString(segment.builder.String())
	}
	return builder.String()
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
	snapshot["output_text"] = transcoder.aggregatedText()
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
