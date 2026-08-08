package modeladapter

import "testing"

// TestNormalizeOpenAIProviderMessagesDropsEmptyAssistantMessage 回归覆盖修复：
// assistant 消息 content 为空字符串且无 tool_calls 时（例如推理输出被截断、
// 或本轮仅产生空文本），normalizeOpenAIProviderMessages 必须丢弃该消息，
// 否则上游 OpenAI 兼容 provider 会以
// "Invalid assistant message: content or tool_calls must be set" 拒绝整个请求。
func TestNormalizeOpenAIProviderMessagesDropsEmptyAssistantMessage(t *testing.T) {
	messages := []Message{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: ""},
		{Role: "assistant", Content: "  "},
		{Role: "user", Content: "world"},
	}

	items, err := normalizeOpenAIProviderMessages(messages, false)
	if err != nil {
		t.Fatalf("normalizeOpenAIProviderMessages returned error: %v", err)
	}

	if len(items) != 2 {
		t.Fatalf("expected empty assistant messages to be dropped, got %d items: %+v", len(items), items)
	}
	for _, item := range items {
		if item["role"] == "assistant" {
			t.Fatalf("expected no assistant message to survive, got %+v", item)
		}
	}
}

// TestNormalizeOpenAIProviderMessagesKeepsAssistantWithToolCalls 确保
// content 为空但携带 tool_calls 的 assistant 消息（标准的“纯工具调用”回合）
// 不受空消息过滤逻辑影响，仍然被正常保留并携带 tool_calls 字段。
func TestNormalizeOpenAIProviderMessagesKeepsAssistantWithToolCalls(t *testing.T) {
	messages := []Message{
		{
			Role:    "assistant",
			Content: "",
			ToolCalls: []ToolCallDescriptor{
				{
					ID:   "call_1",
					Type: "function",
					Function: ToolCallFunctionShape{
						Name:      "ReadFile",
						Arguments: `{"path":"a.go"}`,
					},
				},
			},
		},
	}

	items, err := normalizeOpenAIProviderMessages(messages, false)
	if err != nil {
		t.Fatalf("normalizeOpenAIProviderMessages returned error: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected assistant message with tool_calls to be kept, got %d items", len(items))
	}
	if _, ok := items[0]["tool_calls"]; !ok {
		t.Fatalf("expected tool_calls field to be present, got %+v", items[0])
	}
}

// TestNormalizeOpenAIProviderMessagesKeepsAssistantWithText 确保正常携带
// 文本内容的 assistant 消息不受影响，避免过滤逻辑误伤有效消息。
func TestNormalizeOpenAIProviderMessagesKeepsAssistantWithText(t *testing.T) {
	messages := []Message{
		{Role: "assistant", Content: "some reply"},
	}

	items, err := normalizeOpenAIProviderMessages(messages, false)
	if err != nil {
		t.Fatalf("normalizeOpenAIProviderMessages returned error: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected assistant message with text content to be kept, got %d items", len(items))
	}
	if items[0]["content"] != "some reply" {
		t.Fatalf("expected content to be preserved, got %+v", items[0]["content"])
	}
}
