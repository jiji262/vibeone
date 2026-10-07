package relay

import (
	"strings"
	"testing"
)

func TestConvertResponsesRequestBasics(t *testing.T) {
	input := map[string]any{
		"model":             "vibeone-main",
		"instructions":      "be nice",
		"input":             "hi",
		"max_output_tokens": float64(100),
		"reasoning":         map[string]any{"effort": "high"},
		"stream":            true,
		"store":             false,
		"include":           []any{"reasoning.encrypted_content"},
		"temperature":       0.5,
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	messages, _ := output["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("应生成 system+user 两条消息: %#v", messages)
	}
	system := messages[0].(map[string]any)
	if system["role"] != "system" || system["content"] != "be nice" {
		t.Fatalf("instructions 应转 system 消息: %#v", system)
	}
	user := messages[1].(map[string]any)
	if user["role"] != "user" || user["content"] != "hi" {
		t.Fatalf("字符串 input 应转 user 消息: %#v", user)
	}
	if output["max_tokens"] != float64(100) || output["reasoning_effort"] != "high" {
		t.Fatalf("标量改名错误: %#v", output)
	}
	streamOptions, _ := output["stream_options"].(map[string]any)
	if streamOptions == nil || streamOptions["include_usage"] != true {
		t.Fatalf("流式请求应补 stream_options: %#v", output)
	}
	if output["temperature"] != 0.5 {
		t.Fatal("同名字段应直通")
	}
	for _, gone := range []string{"instructions", "input", "max_output_tokens", "reasoning", "store", "include", "previous_response_id"} {
		if _, exists := output[gone]; exists {
			t.Fatalf("字段 %s 应被移除", gone)
		}
	}
}

func TestConvertResponsesRequestToolHistory(t *testing.T) {
	input := map[string]any{
		"input": []any{
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "input_text", "text": "查天气"},
			}},
			map[string]any{"type": "function_call", "call_id": "call_abc", "name": "get_weather", "arguments": `{"city":"sf"}`},
			map[string]any{"type": "function_call_output", "call_id": "call_abc", "output": "sunny"},
		},
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	messages, _ := output["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("工具调用历史不得丢失: %#v", messages)
	}
	assistant := messages[1].(map[string]any)
	toolCalls, _ := assistant["tool_calls"].([]any)
	if assistant["role"] != "assistant" || len(toolCalls) != 1 {
		t.Fatalf("function_call 应转 assistant tool_calls: %#v", assistant)
	}
	call := toolCalls[0].(map[string]any)
	if call["id"] != "call_abc" {
		t.Fatalf("call_id 必须透传: %#v", call)
	}
	toolMessage := messages[2].(map[string]any)
	if toolMessage["role"] != "tool" || toolMessage["tool_call_id"] != "call_abc" || toolMessage["content"] != "sunny" {
		t.Fatalf("function_call_output 应转 tool 消息: %#v", toolMessage)
	}
}

func TestConvertResponsesRequestParallelToolCalls(t *testing.T) {
	input := map[string]any{
		"input": []any{
			map[string]any{"role": "user", "content": "查两地天气"},
			map[string]any{"type": "function_call", "call_id": "call_a", "name": "get_weather", "arguments": `{"city":"sf"}`},
			map[string]any{"type": "function_call", "call_id": "call_b", "name": "get_weather", "arguments": `{"city":"la"}`},
			map[string]any{"type": "function_call_output", "call_id": "call_a", "output": "sunny"},
			map[string]any{"type": "function_call_output", "call_id": "call_b", "output": "cloudy"},
		},
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	messages, _ := output["messages"].([]any)
	if len(messages) != 4 {
		t.Fatalf("并行工具调用应合并为 user+assistant+tool+tool 四条消息: %#v", messages)
	}
	assistant := messages[1].(map[string]any)
	toolCalls, _ := assistant["tool_calls"].([]any)
	if assistant["role"] != "assistant" || len(toolCalls) != 2 {
		t.Fatalf("连续 function_call 应合并进同一条 assistant 消息: %#v", assistant)
	}
	first := toolCalls[0].(map[string]any)
	second := toolCalls[1].(map[string]any)
	if first["id"] != "call_a" || second["id"] != "call_b" {
		t.Fatalf("tool_calls 顺序与 call_id 必须保留: %#v", toolCalls)
	}
	for i, want := range []string{"call_a", "call_b"} {
		toolMessage := messages[2+i].(map[string]any)
		if toolMessage["role"] != "tool" || toolMessage["tool_call_id"] != want {
			t.Fatalf("tool 应答消息缺失或顺序错误: %#v", toolMessage)
		}
	}
}

func TestConvertResponsesRequestToolsAndChoice(t *testing.T) {
	input := map[string]any{
		"input": "hi",
		"tools": []any{map[string]any{
			"type": "function", "name": "run", "description": "d",
			"parameters": map[string]any{"type": "object"}, "strict": true,
		}},
		"tool_choice": map[string]any{"type": "function", "name": "run"},
		"text": map[string]any{"format": map[string]any{
			"type": "json_schema", "name": "out", "schema": map[string]any{"type": "object"}, "strict": true,
		}},
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	tools, _ := output["tools"].([]any)
	function, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if function == nil || function["name"] != "run" || function["strict"] != true {
		t.Fatalf("tools 应转嵌套形态: %#v", tools)
	}
	choice, _ := output["tool_choice"].(map[string]any)
	choiceFunction, _ := choice["function"].(map[string]any)
	if choiceFunction == nil || choiceFunction["name"] != "run" {
		t.Fatalf("tool_choice 对象形态必须嵌套转换: %#v", choice)
	}
	format, _ := output["response_format"].(map[string]any)
	schema, _ := format["json_schema"].(map[string]any)
	if format["type"] != "json_schema" || schema["name"] != "out" {
		t.Fatalf("text.format 应转 response_format: %#v", format)
	}
	if _, exists := output["text"]; exists {
		t.Fatal("text 字段应被移除")
	}
}

// TestConvertResponsesRequestDropsNonFunctionToolWithWarning 钉住:非 function 工具剔除而不是整轮失败,
// 并把被剔除的 type 交给调用方告知用户;tools 清空时一并删除 tool_choice 与 parallel_tool_calls,
// 否则部分 chat 厂商会因「有 tool_choice 无 tools」或空 tools 数组回 400。
func TestConvertResponsesRequestDropsNonFunctionToolWithWarning(t *testing.T) {
	input := map[string]any{
		"input":               "hi",
		"tools":               []any{map[string]any{"type": "web_search"}},
		"tool_choice":         "required",
		"parallel_tool_calls": true,
	}
	output, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("非 function 工具不应让转换失败: %v", err)
	}
	if len(dropped) != 1 || dropped[0] != "web_search" {
		t.Fatalf("dropped = %v, want [web_search]", dropped)
	}
	for _, key := range []string{"tools", "tool_choice", "parallel_tool_calls"} {
		if _, ok := output[key]; ok {
			t.Fatalf("tools 被全部剔除后不应保留 %s: %#v", key, output[key])
		}
	}
}

// TestConvertResponsesRequestKeepsFunctionToolsWhenMixed 钉住:混合时只剔除非 function,function 照常转换。
func TestConvertResponsesRequestKeepsFunctionToolsWhenMixed(t *testing.T) {
	input := map[string]any{
		"input": "hi",
		"tools": []any{
			map[string]any{"type": "web_search"},
			map[string]any{"type": "function", "name": "read_file", "parameters": map[string]any{"type": "object"}},
		},
		"tool_choice": map[string]any{"type": "web_search"},
	}
	output, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	tools, _ := output["tools"].([]any)
	if len(tools) != 1 || len(dropped) != 1 {
		t.Fatalf("tools=%#v dropped=%v", tools, dropped)
	}
	if _, ok := output["tool_choice"]; ok {
		t.Fatalf("指向被剔除工具类型的 tool_choice 应删除: %#v", output["tool_choice"])
	}
}

// TestConvertResponsesRequestDroppedTypesSortedUnique 钉住:剔除清单排序去重,缺 type 记为 unknown,
// 同一组工具无论顺序都得到同一份清单(日志节流按它做键)。
func TestConvertResponsesRequestDroppedTypesSortedUnique(t *testing.T) {
	input := map[string]any{"input": "hi", "tools": []any{
		map[string]any{"type": "web_search"},
		map[string]any{"type": "file_search"},
		map[string]any{"type": "web_search"},
		map[string]any{},
	}}
	_, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	want := []string{"file_search", "unknown", "web_search"}
	if strings.Join(dropped, ",") != strings.Join(want, ",") {
		t.Fatalf("dropped = %v, want %v", dropped, want)
	}
}

// TestConvertResponsesRequestStillRejectsMalformedTools 钉住:结构错误(非对象、function 缺 name)仍然报错。
func TestConvertResponsesRequestStillRejectsMalformedTools(t *testing.T) {
	for name, tools := range map[string][]any{
		"non-object":         {"web_search"},
		"function-sans-name": {map[string]any{"type": "function"}},
	} {
		if _, _, err := convertResponsesRequestToChatDetailed(map[string]any{"input": "hi", "tools": tools}); err == nil {
			t.Fatalf("%s 应报错", name)
		}
	}
}

func TestConvertResponsesRequestMultimodalContent(t *testing.T) {
	input := map[string]any{
		"input": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "input_text", "text": "看图"},
			map[string]any{"type": "input_image", "image_url": "https://example.com/a.png"},
		}}},
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	messages, _ := output["messages"].([]any)
	parts, _ := messages[0].(map[string]any)["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("多模态 content 应转成 parts 数组: %#v", parts)
	}
	image, _ := parts[1].(map[string]any)
	imageURL, _ := image["image_url"].(map[string]any)
	if image["type"] != "image_url" || imageURL["url"] != "https://example.com/a.png" {
		t.Fatalf("input_image 映射错误: %#v", image)
	}
}
