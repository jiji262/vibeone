package relay

import (
	"strings"
	"testing"
)

func chatResponseFixture() map[string]any {
	return map[string]any{
		"id": "chatcmpl-1", "object": "chat.completion",
		"created": float64(1700000000), "model": "gpt-5.3",
		"choices": []any{map[string]any{
			"finish_reason": "tool_calls",
			"message": map[string]any{
				"role": "assistant", "content": "我来查",
				"tool_calls": []any{map[string]any{
					"id": "call_xyz", "type": "function",
					"function": map[string]any{"name": "get_weather", "arguments": `{"city":"sf"}`},
				}},
			},
		}},
		"usage": map[string]any{
			"prompt_tokens": float64(10), "completion_tokens": float64(5), "total_tokens": float64(15),
			"prompt_tokens_details":     map[string]any{"cached_tokens": float64(3)},
			"completion_tokens_details": map[string]any{"reasoning_tokens": float64(2)},
		},
	}
}

func TestConvertChatResponseToResponses(t *testing.T) {
	response := convertChatResponseToResponses(chatResponseFixture())
	if response["object"] != "response" || response["status"] != "completed" {
		t.Fatalf("顶层字段错误: %#v", response)
	}
	if id, _ := response["id"].(string); !strings.HasPrefix(id, "resp_chatcmpl-1") {
		t.Fatalf("id 应保留上游语义加前缀: %q", id)
	}
	if response["created_at"] != float64(1700000000) || response["model"] != "gpt-5.3" {
		t.Fatalf("created_at/model 透传错误: %#v", response)
	}
	output, _ := response["output"].([]any)
	if len(output) != 2 {
		t.Fatalf("应有 message + function_call 两个 output item: %#v", output)
	}
	message := output[0].(map[string]any)
	content, _ := message["content"].([]any)
	part := content[0].(map[string]any)
	if message["type"] != "message" || part["type"] != "output_text" || part["text"] != "我来查" {
		t.Fatalf("message item 结构错误: %#v", message)
	}
	call := output[1].(map[string]any)
	if call["type"] != "function_call" || call["call_id"] != "call_xyz" || call["name"] != "get_weather" {
		t.Fatalf("call_id 必须透传上游原始 id: %#v", call)
	}
	if response["output_text"] != "我来查" {
		t.Fatalf("output_text 便捷字段错误: %#v", response["output_text"])
	}
	usage, _ := response["usage"].(map[string]any)
	if usage["input_tokens"] != float64(10) || usage["output_tokens"] != float64(5) {
		t.Fatalf("usage 改名错误: %#v", usage)
	}
	inputDetails, _ := usage["input_tokens_details"].(map[string]any)
	outputDetails, _ := usage["output_tokens_details"].(map[string]any)
	if inputDetails["cached_tokens"] != float64(3) || outputDetails["reasoning_tokens"] != float64(2) {
		t.Fatalf("cached/reasoning tokens 必须传递: %#v", usage)
	}
}

func TestConvertChatResponseLengthAndFallbacks(t *testing.T) {
	payload := chatResponseFixture()
	payload["choices"].([]any)[0].(map[string]any)["finish_reason"] = "length"
	delete(payload, "id")
	response := convertChatResponseToResponses(payload)
	if response["status"] != "incomplete" {
		t.Fatalf("length 应转 incomplete: %#v", response["status"])
	}
	details, _ := response["incomplete_details"].(map[string]any)
	if details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details 错误: %#v", details)
	}
	if id, _ := response["id"].(string); !strings.HasPrefix(id, "resp_relay_") {
		t.Fatalf("上游缺 id 应生成兜底: %q", id)
	}
}
