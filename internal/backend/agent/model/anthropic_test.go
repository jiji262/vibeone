package modeladapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnthropicEndpointURL(t *testing.T) {
	tests := []struct {
		name string
		base string
		want string
	}{
		{name: "root", base: "https://api.example.com", want: "https://api.example.com/v1/messages"},
		{name: "path prefix", base: "https://api.example.com/api", want: "https://api.example.com/api/v1/messages"},
		{name: "versioned path prefix", base: "https://api.example.com/api/v1", want: "https://api.example.com/api/v1/messages"},
		{name: "complete endpoint", base: "https://api.example.com/api/v1/messages", want: "https://api.example.com/api/v1/messages"},
		{name: "complete endpoint with query", base: "https://api.example.com/api/v1/messages?tenant=a", want: "https://api.example.com/api/v1/messages?tenant=a"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := anthropicEndpointURL(test.base); got != test.want {
				t.Fatalf("anthropicEndpointURL(%q) = %q, want %q", test.base, got, test.want)
			}
		})
	}
}

func TestApplyAnthropicCompatibleAuthHeaders(t *testing.T) {
	request, err := http.NewRequest(http.MethodPost, "https://api.example.com/v1/messages", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	ApplyAnthropicCompatibleAuthHeaders(request, "Bearer test-key")
	if got := request.Header.Get("x-api-key"); got != "test-key" {
		t.Fatalf("x-api-key = %q", got)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer test-key" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestAnthropicProviderSystemValue(t *testing.T) {
	t.Run("official endpoint keeps Claude Code billing block", func(t *testing.T) {
		value := anthropicProviderSystemValue("https://api.anthropic.com", []string{"custom system"})
		blocks, ok := value.([]map[string]any)
		if !ok || len(blocks) != 2 {
			t.Fatalf("unexpected official system value: %#v", value)
		}
		if got := blocks[0]["text"]; got != anthropicBillingHeaderSystemText {
			t.Fatalf("billing block = %#v", got)
		}
		if got := blocks[1]["text"]; got != "custom system" {
			t.Fatalf("custom system block = %#v", got)
		}
	})

	t.Run("compatible relay omits synthetic billing system", func(t *testing.T) {
		if value := anthropicProviderSystemValue("https://relay.example.com/api", nil); value != nil {
			t.Fatalf("expected nil relay system, got %#v", value)
		}
	})

	t.Run("compatible relay sends user system as string", func(t *testing.T) {
		value := anthropicProviderSystemValue("https://relay.example.com/api", []string{"first", "second"})
		if got, ok := value.(string); !ok || got != "first\n\nsecond" {
			t.Fatalf("unexpected relay system value: %#v", value)
		}
	})
}

func TestAnthropicAdapterOmitsSyntheticSystemForCompatibleRelay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v1/messages" {
			t.Errorf("request path = %q", request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		if system, exists := body["system"]; exists {
			t.Errorf("compatible relay received synthetic system: %#v", system)
		}
		if _, exists := body["thinking"]; !exists {
			t.Error("thinking config missing from relay request")
		}
		if got := countAnthropicCacheControlsForTest(body); got != 1 {
			t.Errorf("compatible relay cache_control count = %d, want 1: %#v", got, body)
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-5\",\"usage\":{\"input_tokens\":1}}}\n\n")
		fmt.Fprint(writer, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"OK\"}}\n\n")
		fmt.Fprint(writer, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n")
		fmt.Fprint(writer, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()

	adapter := NewAnthropicAdapter()
	adapter.client = server.Client()
	text := ""
	err := adapter.Stream(context.Background(), StreamRequest{
		BaseURL:                     server.URL + "/api",
		APIKey:                      "test-key",
		ProviderModelID:             "claude-sonnet-5",
		AnthropicThinkingEffort:     "xhigh",
		AnthropicExtraParamsEnabled: true,
		AnthropicExtraParamsJSON:    `{"messages":[{"role":"user","content":[{"type":"text","text":"Reply exactly OK.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"duplicate marker","cache_control":{"type":"ephemeral"}}]}]}`,
		Messages:                    []Message{{Role: "user", Content: "Reply exactly OK."}},
		MaxTokens:                   32,
		RequestKnobs:                map[string]any{},
	}, func(event ModelEvent) error {
		if event.Kind == ModelEventKindTextDelta {
			text += event.Text
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stream compatible relay: %v", err)
	}
	if text != "OK" {
		t.Fatalf("text = %q", text)
	}
}

// 回归：脏渠道流发出无 name 的 tool_use 块时，content_block_stop 不得把它
// 当成真实工具调用发出（与 openai.go completeTool 的空名防护对称）。
func TestAnthropicDropsUnnamedToolUseBlock(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-5\",\"usage\":{\"input_tokens\":1}}}\n\n")
		fmt.Fprint(writer, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_named\",\"name\":\"Ls\"}}\n\n")
		fmt.Fprint(writer, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\".\\\"}\"}}\n\n")
		fmt.Fprint(writer, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(writer, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_orphan\",\"name\":\"\"}}\n\n")
		fmt.Fprint(writer, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\".\\\"}\"}}\n\n")
		fmt.Fprint(writer, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n")
		fmt.Fprint(writer, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":1}}\n\n")
		fmt.Fprint(writer, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()

	adapter := NewAnthropicAdapter()
	adapter.client = server.Client()
	var toolCompleted []ModelEvent
	err := adapter.Stream(context.Background(), StreamRequest{
		BaseURL:         server.URL + "/api",
		APIKey:          "test-key",
		ModelCallID:     "mc-test",
		ProviderModelID: "claude-sonnet-5",
		Messages:        []Message{{Role: "user", Content: "list files"}},
		MaxTokens:       32,
	}, func(event ModelEvent) error {
		if event.Kind == ModelEventKindToolLikeCompleted {
			toolCompleted = append(toolCompleted, event)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stream failed: %v", err)
	}
	if len(toolCompleted) != 1 {
		t.Fatalf("expected exactly 1 tool invocation, got %d: %+v", len(toolCompleted), toolCompleted)
	}
	invocation := toolCompleted[0].ToolInvocation
	if invocation == nil || invocation.ToolName != "Ls" {
		t.Fatalf("expected the named Ls invocation to survive, got %+v", invocation)
	}
}

func TestAnthropicMessageCacheBreakpointsPreserveAppendOnlyHistory(t *testing.T) {
	for size := 1; size <= 32; size++ {
		t.Run(fmt.Sprintf("size_%02d", size), func(t *testing.T) {
			previous := anthropicMessagesForAppendOnlyTest(size)
			current := anthropicMessagesForAppendOnlyTest(size + 1)

			applyAnthropicMessageCacheBreakpoints(previous)
			applyAnthropicMessageCacheBreakpoints(current)

			want := mustMarshalAnthropicMessagesForTest(t, previous)
			got := mustMarshalAnthropicMessagesForTest(t, current[:len(previous)])
			if got != want {
				t.Fatalf("historical message prefix changed after append\nwant: %s\ngot:  %s", want, got)
			}
		})
	}
}

func countAnthropicCacheControlsForTest(value any) int {
	count := 0
	switch item := value.(type) {
	case map[string]any:
		if _, ok := item["cache_control"]; ok {
			count++
		}
		for _, child := range item {
			count += countAnthropicCacheControlsForTest(child)
		}
	case []any:
		for _, child := range item {
			count += countAnthropicCacheControlsForTest(child)
		}
	case []map[string]any:
		for _, child := range item {
			count += countAnthropicCacheControlsForTest(child)
		}
	}
	return count
}

func anthropicMessagesForAppendOnlyTest(count int) []anthropicMessage {
	messages := make([]anthropicMessage, 0, count)
	for index := 0; index < count; index++ {
		messages = append(messages, anthropicMessage{
			Role: "user",
			Content: []map[string]any{{
				"type": "text",
				"text": fmt.Sprintf("message-%02d", index),
			}},
		})
	}
	return messages
}

func mustMarshalAnthropicMessagesForTest(t *testing.T, messages []anthropicMessage) string {
	t.Helper()
	payload, err := json.Marshal(messages)
	if err != nil {
		t.Fatalf("marshal anthropic messages: %v", err)
	}
	return string(payload)
}
