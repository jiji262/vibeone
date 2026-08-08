package modeladapter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// collectToolCompletedEvents 驱动 adapter.Stream 并收集全部 ToolLikeCompleted 事件。
func collectToolCompletedEvents(t *testing.T, endpoint string, sseLines []string) []ModelEvent {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		for _, line := range sseLines {
			fmt.Fprint(writer, line+"\n\n")
		}
	}))
	defer server.Close()

	adapter := NewOpenAIAdapter()
	adapter.client = server.Client()

	var toolCompleted []ModelEvent
	err := adapter.Stream(context.Background(), StreamRequest{
		BaseURL:         server.URL + endpoint,
		APIKey:          "test-key",
		ModelCallID:     "mc-test",
		ProviderModelID: "deepseek-v4-flash-free",
		OpenAIEndpoint:  endpoint,
		Messages:        []Message{{Role: "user", Content: "list files"}},
		MaxTokens:       64,
	}, func(event ModelEvent) error {
		if event.Kind == ModelEventKindToolLikeCompleted {
			toolCompleted = append(toolCompleted, event)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stream failed: %v", err)
	}
	return toolCompleted
}

// 回归：Responses 流中 function_call_arguments 事件 item_id 与 output_item 不一致时，
// 只有 args、无名字无 call_id 的孤儿 accumulator 不得被当成真实工具调用发出
// （否则 forwarder 会以 "tool invocation is not enabled in mode ..." 致命终止整个会话）。
func TestOpenAIResponsesDropsOrphanToolAccumulator(t *testing.T) {
	toolCompleted := collectToolCompletedEvents(t, "/v1/responses", []string{
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"call_abc","call_id":"call_abc","name":"Ls","status":"in_progress"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_mismatch","delta":"{\"path\":\".\"}"}`,
		`data: {"type":"response.function_call_arguments.done","output_index":0,"item_id":"fc_mismatch","arguments":"{\"path\":\".\"}"}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"call_abc","call_id":"call_abc","name":"Ls","status":"completed"}}`,
		`data: [DONE]`,
	})

	if len(toolCompleted) != 1 {
		t.Fatalf("expected exactly 1 tool invocation, got %d: %+v", len(toolCompleted), toolCompleted)
	}
	invocation := toolCompleted[0].ToolInvocation
	if invocation == nil || invocation.ToolName != "Ls" {
		t.Fatalf("expected the named Ls invocation to survive, got %+v", invocation)
	}
	if invocation.CallID == "" {
		t.Fatalf("expected the named invocation to keep its call id")
	}
}

// 回归：chat/completions 流中 index 从未收到 id/name 的孤儿 tool_call delta 同样不得发出。
func TestOpenAIChatCompletionsDropsOrphanToolAccumulator(t *testing.T) {
	toolCompleted := collectToolCompletedEvents(t, "/v1/chat/completions", []string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"Ls"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{\"path\":\".\"}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
	})

	if len(toolCompleted) != 1 {
		t.Fatalf("expected exactly 1 tool invocation, got %d: %+v", len(toolCompleted), toolCompleted)
	}
	invocation := toolCompleted[0].ToolInvocation
	if invocation == nil || invocation.ToolName != "Ls" {
		t.Fatalf("expected the named Ls invocation to survive, got %+v", invocation)
	}
}

// 回归：chat/completions 流在没有 finish_reason 也没有 [DONE] 的情况下中断时，
// 流末 flush 循环同样不得发出孤儿。
func TestOpenAIChatCompletionsDropsOrphanOnTruncatedStream(t *testing.T) {
	toolCompleted := collectToolCompletedEvents(t, "/v1/chat/completions", []string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"Ls"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{\"path\":\".\"}"}}]},"finish_reason":null}]}`,
	})

	if len(toolCompleted) != 1 {
		t.Fatalf("expected exactly 1 tool invocation, got %d: %+v", len(toolCompleted), toolCompleted)
	}
	invocation := toolCompleted[0].ToolInvocation
	if invocation == nil || invocation.ToolName != "Ls" {
		t.Fatalf("expected the named Ls invocation to survive, got %+v", invocation)
	}
}
