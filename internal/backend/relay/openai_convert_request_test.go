package relay

import (
	"strings"
	"testing"
)

func TestConvertResponsesRequestBasics(t *testing.T) {
	input := map[string]any{
		"model":             "cursorhub-main",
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

func TestConvertResponsesRequestRejectsNonFunctionTool(t *testing.T) {
	input := map[string]any{
		"input": "hi",
		"tools": []any{map[string]any{"type": "web_search"}},
	}
	if _, err := convertResponsesRequestToChat(input); err == nil || !strings.Contains(err.Error(), "web_search") {
		t.Fatalf("非 function 工具应显式报错而非静默丢弃,得到 %v", err)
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
