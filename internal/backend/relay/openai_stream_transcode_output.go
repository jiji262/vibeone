package relay

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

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
	return &upstreamStreamError{message: message}
}

// upstreamStreamError 是上游在流内夹带的 error 帧;与写回客户端失败区分,诊断按上游失败记录。
type upstreamStreamError struct{ message string }

func (err *upstreamStreamError) Error() string { return "上游流内错误: " + err.message }

// feedFailureOutcome 把 feed 的失败分成上游流内错误与写回客户端失败两种终态。
func feedFailureOutcome(err error) streamOutcome {
	var upstreamErr *upstreamStreamError
	if errors.As(err, &upstreamErr) {
		return streamOutcome{upstreamErr: err}
	}
	return streamOutcome{writeErr: err}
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
