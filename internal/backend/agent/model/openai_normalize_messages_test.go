package modeladapter

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
)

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

func TestNormalizeOpenAIProviderMessagesParallelReasoningToolPass(t *testing.T) {
	left, right := routerReasoningToolCall("call_a"), routerReasoningToolCall("call_b")
	left.Content, left.ReasoningContent = "First file.", "reason a"
	right.Content, right.ReasoningContent = "Second file.", "reason b"
	right.ReasoningSignature = "ciphertext-b"
	right.OpenAIResponsesReasoningID = "rs_b"
	right.OpenAIResponsesReasoningSummary = json.RawMessage(`[{"type":"summary_text","text":"second"}]`)
	messages := sanitizeProviderMessages([]Message{
		{Role: "user", Content: "read files"}, left,
		{Role: "assistant", Content: "Also check the second.", ReasoningContent: "explanation"}, right,
		routerToolResult("call_b"), routerToolResult("call_a"),
	})
	before, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	_, responsesBefore, err := normalizeOpenAIResponsesInput(messages)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := normalizeOpenAIProviderMessages(messages, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) != 4 || wire[1]["content"] != "First file.\n\nAlso check the second.\n\nSecond file." || wire[1]["reasoning_content"] != "reason a\n\nexplanation\n\nreason b" {
		t.Fatalf("parallel pass projection lost text/reasoning: %#v", wire)
	}
	calls := wire[1]["tool_calls"].([]providerToolCallDescriptor)
	if len(calls) != 2 || calls[0].ID != "call_a" || calls[1].ID != "call_b" || calls[0].Index != 0 || calls[1].Index != 1 || calls[0].Function != left.ToolCalls[0].Function || calls[1].Function != right.ToolCalls[0].Function {
		t.Fatalf("call order/descriptors changed: %#v", calls)
	}
	if wire[2]["tool_call_id"] != "call_b" || wire[3]["tool_call_id"] != "call_a" || wire[2]["content"] != "result-call_b" || wire[3]["content"] != "result-call_a" {
		t.Fatalf("result order/content changed: %#v", wire)
	}
	assertStrictChatToolSequence(t, wire)
	after, _ := json.Marshal(messages)
	_, responsesAfter, err := normalizeOpenAIResponsesInput(messages)
	if err != nil || string(before) != string(after) || !reflect.DeepEqual(responsesBefore, responsesAfter) {
		t.Fatalf("Chat projection changed stored Responses reasoning: err=%v before=%s after=%s", err, before, after)
	}
}

func TestNormalizeOpenAIProviderMessagesParallelPassBoundaries(t *testing.T) {
	first := routerReasoningToolCall("call_a")
	second := routerReasoningToolCall("call_b")
	second.ReasoningSignature = "ciphertext-b"
	for _, boundary := range []Message{{Role: "user", Content: "next"}, {Role: "system", Content: "instruction"}} {
		messages := []Message{first, routerToolResult("call_a"), boundary, second, routerToolResult("call_b")}
		wire, err := normalizeOpenAIProviderMessages(messages, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(wire) != 5 || wire[2]["role"] != boundary.Role || len(wire[0]["tool_calls"].([]providerToolCallDescriptor)) != 1 || len(wire[3]["tool_calls"].([]providerToolCallDescriptor)) != 1 {
			t.Fatalf("projection crossed boundary: %#v", wire)
		}
		assertStrictChatToolSequence(t, wire)
	}
	// A new assistant call after results is a separate pass, even without a
	// user message. Text between parallel results follows the result block.
	wire, err := normalizeOpenAIProviderMessages([]Message{
		first, second, routerToolResult("call_a"),
		{Role: "assistant", Content: "File a has arrived.", ReasoningContent: "after a"},
		routerToolResult("call_b"), first, routerToolResult("call_a"),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) != 6 || wire[1]["tool_call_id"] != "call_a" || wire[2]["tool_call_id"] != "call_b" || wire[3]["content"] != "File a has arrived." || wire[3]["reasoning_content"] != "after a" || len(wire[4]["tool_calls"].([]providerToolCallDescriptor)) != 1 {
		t.Fatalf("interleaved text or separate pass changed: %#v", wire)
	}
	assertStrictChatToolSequence(t, wire)
}

func TestNormalizeOpenAIProviderMessagesParallelPassPreservesPartsAndReasoningOnlyPrefix(t *testing.T) {
	call := routerReasoningToolCall("call_a")
	image := toolImageMessageForTest()
	image.Role, image.ToolCallID, image.Name = "assistant", "", ""
	wire, err := normalizeOpenAIProviderMessages([]Message{
		{Role: "assistant", Content: "Before image."}, image,
		{Role: "assistant", ReasoningContent: "reasoning-only"}, call,
		routerToolResult("call_a"),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	parts, ok := wire[0]["content"].([]map[string]any)
	if len(wire) != 2 || !ok || len(parts) != 3 || parts[0]["text"] != "Before image." || parts[2]["type"] != "image_url" || wire[0]["reasoning_content"] != "reasoning-only" {
		t.Fatalf("parts or reasoning-only prefix lost: %#v", wire)
	}
	assertStrictChatToolSequence(t, wire)
}

func TestNormalizeOpenAIProviderMessagesRejectsDifferentlyNamedParallelPass(t *testing.T) {
	left, right := routerReasoningToolCall("call_a"), routerReasoningToolCall("call_b")
	left.Name, right.Name = "first", "second"
	if _, err := normalizeOpenAIProviderMessages([]Message{left, right, routerToolResult("call_a"), routerToolResult("call_b")}, false); err == nil {
		t.Fatal("differently named assistant identities silently combined")
	}
}

// 夹在结果之间的纯推理没有合法位置:并进本轮的调用消息,相同内容只留一份,不能丢也不能让请求失败。
func TestNormalizeOpenAIProviderMessagesFoldsInterleavedReasoning(t *testing.T) {
	left, right := routerReasoningToolCall("call_a"), routerReasoningToolCall("call_b")
	left.ReasoningContent, right.ReasoningContent = "plan", ""
	wire, err := normalizeOpenAIProviderMessages([]Message{
		left, right, routerToolResult("call_a"),
		{Role: "assistant", ReasoningContent: "plan"}, {Role: "assistant", ReasoningContent: "reasoning after result a"},
		routerToolResult("call_b"),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	assertStrictChatToolSequence(t, wire)
	if got := wire[0]["reasoning_content"]; len(wire) != 3 || got != "plan\n\nreasoning after result a" {
		t.Fatalf("wire = %#v", wire)
	}
}

// 不需要合并的推理必须逐字节保留:去掉首尾换行会让进行中的会话前缀全部失效,也与模型原始输出对不上。
func TestNormalizeOpenAIProviderMessagesKeepsReasoningBytes(t *testing.T) {
	call := routerReasoningToolCall("call_a")
	call.ReasoningContent = "\nplan it\n"
	wire, err := normalizeOpenAIProviderMessages([]Message{call, routerToolResult("call_a")}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := wire[0]["reasoning_content"]; got != "\nplan it\n" {
		t.Fatalf("reasoning_content = %q", got)
	}
}

// 同一次响应的正文可能在工具结果之后才落盘:它与调用带着同一份加密推理,重复发送会被上游拒绝。
func TestNormalizeOpenAIResponsesInputEmitsReasoningOnce(t *testing.T) {
	call := routerReasoningToolCall("call_a")
	text := call
	text.ToolCalls, text.Content = nil, "explanation"
	_, items, err := normalizeOpenAIResponsesInput([]Message{
		{Role: "user", Content: "go"}, call, routerToolResult("call_a"), text, {Role: "user", Content: "next"},
	})
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, item := range items {
		kinds = append(kinds, fmt.Sprint(item["type"], item["role"]))
	}
	want := []string{"<nil>user", "reasoning<nil>", "function_call<nil>", "function_call_output<nil>", "<nil>assistant", "<nil>user"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("items = %v, want %v", kinds, want)
	}
}

func assertStrictChatToolSequence(t *testing.T, wire []map[string]any) {
	t.Helper()
	pending := make(map[string]bool)
	for _, item := range wire {
		if len(pending) > 0 && item["role"] != "tool" {
			t.Fatalf("non-tool message before all results: %#v pending=%v", wire, pending)
		}
		if item["role"] == "tool" {
			id, _ := item["tool_call_id"].(string)
			if !pending[id] {
				t.Fatalf("unmatched tool result %q: %#v", id, wire)
			}
			delete(pending, id)
		}
		if calls, ok := item["tool_calls"].([]providerToolCallDescriptor); ok {
			for _, call := range calls {
				pending[call.ID] = true
			}
		}
	}
	if len(pending) > 0 {
		t.Fatalf("missing tool results: %v", pending)
	}
}
