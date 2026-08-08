package relay

import (
	"fmt"
	"time"
)

// convertChatResponseToResponses 把非流式 Chat Completions 响应转成 Responses
// 响应(r3 §2 规格)。n>1 的多 choice 无损转换不可行,只取 choices[0]。
func convertChatResponseToResponses(payload map[string]any) map[string]any {
	message, finishReason := firstChatChoice(payload)
	output, outputText := responsesOutputFromChatMessage(message)
	response := map[string]any{
		"id":          responsesIDFromChat(payload["id"]),
		"object":      "response",
		"created_at":  chatCreatedAt(payload["created"]),
		"model":       payload["model"],
		"output":      output,
		"output_text": outputText,
	}
	applyResponsesStatus(response, finishReason)
	if usage, ok := payload["usage"].(map[string]any); ok {
		response["usage"] = responsesUsageFromChatUsage(usage)
	}
	return response
}

func firstChatChoice(payload map[string]any) (map[string]any, string) {
	choices, _ := payload["choices"].([]any)
	if len(choices) == 0 {
		return nil, ""
	}
	choice, _ := choices[0].(map[string]any)
	if choice == nil {
		return nil, ""
	}
	message, _ := choice["message"].(map[string]any)
	finishReason, _ := choice["finish_reason"].(string)
	return message, finishReason
}

// responsesOutputFromChatMessage 从 chat message 生成 output 数组:
// 文本转 message item,tool_calls 逐个转 function_call item(call_id 透传)。
func responsesOutputFromChatMessage(message map[string]any) ([]any, string) {
	output := make([]any, 0, 2)
	outputText := ""
	if message == nil {
		return output, outputText
	}
	if text, ok := message["content"].(string); ok && text != "" {
		outputText = text
		output = append(output, map[string]any{
			"id": "msg_0", "type": "message", "status": "completed", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
		})
	}
	toolCalls, _ := message["tool_calls"].([]any)
	for index, raw := range toolCalls {
		call, _ := raw.(map[string]any)
		if call == nil {
			continue
		}
		callID, _ := call["id"].(string)
		if callID == "" {
			callID = fmt.Sprintf("call_%d", index)
		}
		item := map[string]any{
			"id": fmt.Sprintf("fc_%d", index), "type": "function_call",
			"status": "completed", "call_id": callID,
		}
		if function, ok := call["function"].(map[string]any); ok {
			item["name"] = function["name"]
			item["arguments"] = function["arguments"]
		}
		output = append(output, item)
	}
	return output, outputText
}

// applyResponsesStatus 按 chat finish_reason 写 responses 顶层状态,
// 不能像 EasyAIConfig 一样固定写 completed(r3 §2 finish_reason 行)。
func applyResponsesStatus(response map[string]any, finishReason string) {
	switch finishReason {
	case "length":
		response["status"] = "incomplete"
		response["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	case "content_filter":
		response["status"] = "failed"
		response["error"] = map[string]any{
			"type": "server_error", "message": "上游因内容过滤终止输出", "code": "content_filter",
		}
	default:
		response["status"] = "completed"
	}
}

// responsesUsageFromChatUsage 改名 usage 字段,并补上 EasyAIConfig 遗漏的
// cached_tokens / reasoning_tokens 传递(r3 §6.8)。
func responsesUsageFromChatUsage(usage map[string]any) map[string]any {
	converted := map[string]any{
		"input_tokens":  usage["prompt_tokens"],
		"output_tokens": usage["completion_tokens"],
		"total_tokens":  usage["total_tokens"],
	}
	if details, ok := usage["prompt_tokens_details"].(map[string]any); ok {
		if cached, ok := details["cached_tokens"]; ok {
			converted["input_tokens_details"] = map[string]any{"cached_tokens": cached}
		}
	}
	if details, ok := usage["completion_tokens_details"].(map[string]any); ok {
		if reasoning, ok := details["reasoning_tokens"]; ok {
			converted["output_tokens_details"] = map[string]any{"reasoning_tokens": reasoning}
		}
	}
	return converted
}

// responsesIDFromChat 保留上游 id 语义并加前缀标记;缺 id 才生成兜底,
// 避免"客户端以为是上游 id 实际是代理伪造"的静默污染(r3 §5.3)。
func responsesIDFromChat(raw any) string {
	if id, ok := raw.(string); ok && id != "" {
		return "resp_" + id
	}
	return fmt.Sprintf("resp_relay_%d", time.Now().UnixMilli())
}

func chatCreatedAt(raw any) any {
	if created, ok := raw.(float64); ok && created > 0 {
		return created
	}
	return time.Now().Unix()
}
