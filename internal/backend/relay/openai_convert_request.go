package relay

import (
	"encoding/json"
	"fmt"
	"strings"
)

// convertResponsesRequestToChat 把 Responses API 请求体转成 Chat Completions 请求体。
// 输入是客户端原始 JSON(map 形态),规则见 r3 报告 §1;未知同名标量字段直通。
func convertResponsesRequestToChat(payload map[string]any) (map[string]any, error) {
	output := make(map[string]any, len(payload))
	for key, value := range payload {
		output[key] = value
	}
	messages, err := chatMessagesFromResponsesInput(payload["instructions"], payload["input"])
	if err != nil {
		return nil, err
	}
	output["messages"] = messages
	delete(output, "instructions")
	delete(output, "input")
	if tools, ok := payload["tools"].([]any); ok {
		converted, err := chatToolsFromResponsesTools(tools)
		if err != nil {
			return nil, err
		}
		output["tools"] = converted
	}
	convertResponsesScalarsToChat(payload, output)
	return output, nil
}

// convertResponsesScalarsToChat 搬运标量字段:改名、嵌套调整与不可转字段的显式丢弃。
func convertResponsesScalarsToChat(input map[string]any, output map[string]any) {
	if value, ok := input["max_output_tokens"]; ok {
		output["max_tokens"] = value
		delete(output, "max_output_tokens")
	}
	if _, ok := input["reasoning"]; ok {
		if reasoning, ok := input["reasoning"].(map[string]any); ok {
			if effort, ok := reasoning["effort"].(string); ok && effort != "" {
				output["reasoning_effort"] = effort
			}
		}
		delete(output, "reasoning")
	}
	if choice, ok := input["tool_choice"].(map[string]any); ok {
		// responses 的 {type:"function",name} 与 chat 的嵌套形态不同构,必须转换。
		if name, _ := choice["name"].(string); choice["type"] == "function" && name != "" {
			output["tool_choice"] = map[string]any{
				"type": "function", "function": map[string]any{"name": name},
			}
		}
	}
	if text, ok := input["text"].(map[string]any); ok {
		if format, ok := text["format"].(map[string]any); ok {
			output["response_format"] = chatResponseFormatFromResponsesFormat(format)
		}
		delete(output, "text")
	}
	if isTrue(output["stream"]) {
		// 让上游在最后一个 chunk 带 usage,转译器才能把计费信息还给客户端。
		output["stream_options"] = map[string]any{"include_usage": true}
	}
	// chat 协议无服务端会话与按需展开概念,显式丢弃避免上游拒绝未知字段;
	// 多轮历史由客户端在 input 里带全量(Codex 默认 store:false 即此模式)。
	delete(output, "store")
	delete(output, "previous_response_id")
	delete(output, "include")
}

// chatResponseFormatFromResponsesFormat 把 responses 的 text.format(扁平)
// 转成 chat 的 response_format(json_schema 需嵌套一层)。
func chatResponseFormatFromResponsesFormat(format map[string]any) map[string]any {
	formatType, _ := format["type"].(string)
	if formatType != "json_schema" {
		return map[string]any{"type": formatType}
	}
	schema := map[string]any{}
	for _, key := range []string{"name", "schema", "strict", "description"} {
		if value, ok := format[key]; ok {
			schema[key] = value
		}
	}
	return map[string]any{"type": "json_schema", "json_schema": schema}
}

// chatMessagesFromResponsesInput:instructions 转开头的 system 消息,
// input 按 string / item 数组两种形态展开。
func chatMessagesFromResponsesInput(instructions any, input any) ([]any, error) {
	messages := make([]any, 0, 8)
	if text, ok := instructions.(string); ok && strings.TrimSpace(text) != "" {
		messages = append(messages, map[string]any{"role": "system", "content": text})
	}
	switch typed := input.(type) {
	case nil:
	case string:
		messages = append(messages, map[string]any{"role": "user", "content": typed})
	case []any:
		for _, item := range typed {
			entry, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("input 数组元素必须是对象")
			}
			converted, err := chatMessageFromResponsesItem(entry)
			if err != nil {
				return nil, err
			}
			messages = appendChatMessages(messages, converted)
		}
	default:
		return nil, fmt.Errorf("input 字段必须是字符串或数组")
	}
	return messages, nil
}

// appendChatMessages 追加转换结果;连续 function_call 产生的 assistant
// tool_calls 消息合并进前一条,满足 chat 协议「带 tool_calls 的 assistant
// 消息必须紧跟应答全部 call_id 的 tool 消息」的校验(并行工具调用场景)。
func appendChatMessages(messages []any, converted []any) []any {
	for _, message := range converted {
		if mergeToolCallsIntoPrevious(messages, message) {
			continue
		}
		messages = append(messages, message)
	}
	return messages
}

// mergeToolCallsIntoPrevious:当前与前一条都是「仅含 tool_calls 的 assistant
// 消息」时,把当前的 tool_calls 并入前一条并返回 true。
func mergeToolCallsIntoPrevious(messages []any, message any) bool {
	if len(messages) == 0 {
		return false
	}
	current, ok := toolCallsOnlyMessage(message)
	if !ok {
		return false
	}
	previous, ok := toolCallsOnlyMessage(messages[len(messages)-1])
	if !ok {
		return false
	}
	previous["tool_calls"] = append(previous["tool_calls"].([]any), current["tool_calls"].([]any)...)
	return true
}

// toolCallsOnlyMessage 判断消息是否为不带 content、仅含 tool_calls 的
// assistant 消息(即 function_call item 的转换产物)。
func toolCallsOnlyMessage(message any) (map[string]any, bool) {
	entry, ok := message.(map[string]any)
	if !ok || entry["role"] != "assistant" {
		return nil, false
	}
	if _, hasContent := entry["content"]; hasContent {
		return nil, false
	}
	calls, ok := entry["tool_calls"].([]any)
	return entry, ok && len(calls) > 0
}

// chatMessageFromResponsesItem 转换单个 input item。function_call /
// function_call_output 必须映射而不能静默丢弃(EasyAIConfig 缺陷 r3 §6.6);
// 未识别 item 类型跳过,绝不把原始 JSON 字符串化混入文本(r3 §6.7)。
func chatMessageFromResponsesItem(item map[string]any) ([]any, error) {
	itemType, _ := item["type"].(string)
	switch itemType {
	case "function_call":
		callID, _ := item["call_id"].(string)
		name, _ := item["name"].(string)
		arguments, _ := item["arguments"].(string)
		if callID == "" || name == "" {
			return nil, fmt.Errorf("function_call 项缺少 call_id 或 name")
		}
		return []any{map[string]any{
			"role": "assistant",
			"tool_calls": []any{map[string]any{
				"id": callID, "type": "function",
				"function": map[string]any{"name": name, "arguments": arguments},
			}},
		}}, nil
	case "function_call_output":
		callID, _ := item["call_id"].(string)
		if callID == "" {
			return nil, fmt.Errorf("function_call_output 项缺少 call_id")
		}
		return []any{map[string]any{
			"role": "tool", "tool_call_id": callID,
			"content": stringifyResponsesOutput(item["output"]),
		}}, nil
	case "", "message":
		role, _ := item["role"].(string)
		if role == "" {
			role = "user"
		}
		content, err := chatContentFromResponsesContent(role, item["content"])
		if err != nil {
			return nil, err
		}
		if content == nil {
			return nil, nil
		}
		return []any{map[string]any{"role": role, "content": content}}, nil
	default:
		return nil, nil
	}
}

// chatContentFromResponsesContent 转换消息 content:纯文本合并成字符串,
// 含图片时输出 chat parts 数组;assistant 消息 chat 侧只认字符串,丢图取文。
func chatContentFromResponsesContent(role string, content any) (any, error) {
	switch typed := content.(type) {
	case nil:
		return nil, nil
	case string:
		return typed, nil
	case []any:
		var texts []string
		var parts []any
		for _, block := range typed {
			entry, ok := block.(map[string]any)
			if !ok {
				continue
			}
			switch entry["type"] {
			case "input_text", "output_text", "text":
				if text, ok := entry["text"].(string); ok {
					texts = append(texts, text)
					parts = append(parts, map[string]any{"type": "text", "text": text})
				}
			case "input_image":
				if url, ok := entry["image_url"].(string); ok && url != "" {
					parts = append(parts, map[string]any{
						"type": "image_url", "image_url": map[string]any{"url": url},
					})
				}
			}
			// 其余块类型(input_file / file_id 图片)无 chat 等价物,显式跳过。
		}
		if role == "assistant" || len(parts) == len(texts) {
			joined := strings.Join(texts, "")
			if joined == "" {
				return nil, nil
			}
			return joined, nil
		}
		return parts, nil
	default:
		return nil, fmt.Errorf("content 字段必须是字符串或数组")
	}
}

// chatToolsFromResponsesTools 把 responses 扁平工具定义转成 chat 嵌套形态;
// 非 function 工具(web_search 等)无 chat 等价物,显式报错而非静默丢弃。
func chatToolsFromResponsesTools(tools []any) ([]any, error) {
	converted := make([]any, 0, len(tools))
	for _, tool := range tools {
		entry, ok := tool.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("tools 数组元素必须是对象")
		}
		toolType, _ := entry["type"].(string)
		if toolType != "function" {
			return nil, fmt.Errorf("工具类型 %q 无法转换为 chat 形态", toolType)
		}
		function := map[string]any{}
		for _, key := range []string{"name", "description", "parameters", "strict"} {
			if value, ok := entry[key]; ok {
				function[key] = value
			}
		}
		if function["name"] == nil {
			return nil, fmt.Errorf("function 工具缺少 name")
		}
		converted = append(converted, map[string]any{"type": "function", "function": function})
	}
	return converted, nil
}

// stringifyResponsesOutput:工具输出 string 直用,结构化输出 JSON 序列化兜底。
func stringifyResponsesOutput(output any) string {
	if text, ok := output.(string); ok {
		return text
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func isTrue(value any) bool {
	flag, ok := value.(bool)
	return ok && flag
}
