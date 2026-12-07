package modeladapter

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	legacyruntime "cursor/internal/runtime"
)

type recordingModelAdapter struct {
	request StreamRequest
}

func (adapter *recordingModelAdapter) Stream(_ context.Context, req StreamRequest, _ func(ModelEvent) error) error {
	adapter.request = req
	return nil
}

type staticChannelResolver struct {
	channel *legacyruntime.ResolvedChannel
}

func (resolver staticChannelResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	return resolver.channel, nil
}

func (staticChannelResolver) ProviderStreamIdleTimeout(context.Context) time.Duration {
	return time.Second
}

func TestRouterRuntimeDisabledClearsReasoningEffort(t *testing.T) {
	openAI := &recordingModelAdapter{}
	router := &Router{
		openai: openAI,
		resolver: staticChannelResolver{channel: &legacyruntime.ResolvedChannel{
			ID:              "channel-a",
			Provider:        "openai",
			Model:           "grok-composer-2.5-fast",
			ReasoningEffort: "medium",
		}},
	}
	requestKnobs := map[string]any{"reasoning_effort": "medium"}

	err := router.Stream(context.Background(), StreamRequest{
		ModelID:        "channel-a",
		ThinkingEffort: "disabled",
		RequestKnobs:   requestKnobs,
	}, func(ModelEvent) error { return nil })
	if err != nil {
		t.Fatalf("Stream returned error: %v", err)
	}
	if got := openAI.request.ReasoningEffort; got != "" {
		t.Fatalf("ReasoningEffort = %q, want blank", got)
	}
	if _, exists := openAI.request.RequestKnobs["reasoning_effort"]; exists {
		t.Fatalf("reasoning_effort knob should be removed: %#v", openAI.request.RequestKnobs)
	}
}

func TestSanitizeProviderMessagesMergesLegacyAssistantTextAndToolCallTurnsIdempotently(t *testing.T) {
	input := []Message{
		{
			Role:             "assistant",
			Content:          "Now let me pass stream.Mode in service.go.",
			ReasoningContent: "I need to update service.go.",
		},
		{
			Role:             "assistant",
			Content:          "",
			ReasoningContent: "I need to update service.go.",
			ToolCalls: []ToolCallDescriptor{
				{
					ID:   "call_1",
					Type: "function",
					Function: ToolCallFunctionShape{
						Name:      "PatchEdit",
						Arguments: `{"path":"/workspace/service.go"}`,
					},
				},
			},
		},
		{
			Role:       "tool",
			Content:    `{"success":{"path":"/workspace/service.go"}}`,
			ToolCallID: "call_1",
			Name:       "PatchEdit",
		},
	}

	first := sanitizeProviderMessages(input)
	if len(first) != 2 {
		t.Fatalf("message count = %d, want 2: %#v", len(first), first)
	}

	assistant := first[0]
	if assistant.Content != input[0].Content {
		t.Fatalf("assistant content = %q", assistant.Content)
	}
	if assistant.ReasoningContent != input[0].ReasoningContent {
		t.Fatalf("assistant reasoning = %q, want one copy of %q", assistant.ReasoningContent, input[0].ReasoningContent)
	}
	if len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID != "call_1" {
		t.Fatalf("assistant tool calls = %#v", assistant.ToolCalls)
	}

	second := sanitizeProviderMessages(first)
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("sanitizing normalized messages changed them:\nfirst: %#v\nsecond: %#v", first, second)
	}
}

func routerReasoningToolCall(id string) Message {
	return Message{
		Role:                            "assistant",
		ReasoningSignature:              "ciphertext-a",
		ReasoningSignatureSource:        ReasoningSignatureSourceOpenAIResponses,
		OpenAIResponsesReasoningID:      "rs_a",
		OpenAIResponsesReasoningStatus:  "completed",
		OpenAIResponsesReasoningSummary: json.RawMessage(`[{"type":"summary_text","text":"first"}]`),
		ToolCalls: []ToolCallDescriptor{{
			ID: id, Type: "function", OpenAIResponsesCallID: id,
			Function: ToolCallFunctionShape{Name: "read_file", Arguments: `{"path":"fixture"}`},
		}},
	}
}

func routerToolResult(id string) Message {
	return Message{Role: "tool", ToolCallID: id, Name: "read_file", Content: "result-" + id}
}

func assertRouterSanitationStable(t *testing.T, input []Message) []Message {
	t.Helper()
	original := make([]Message, len(input))
	for i, message := range input {
		original[i] = cloneProviderMessage(message)
	}
	first := sanitizeProviderMessages(input)
	if !reflect.DeepEqual(input, original) {
		t.Fatal("sanitation mutated source messages")
	}
	if second := sanitizeProviderMessages(first); !reflect.DeepEqual(first, second) {
		t.Fatalf("sanitation not idempotent: first=%#v second=%#v", first, second)
	}
	return first
}

func assertRouterResponsesReplay(t *testing.T, sanitized []Message, calls []Message, merged bool) {
	t.Helper()
	original := make([]Message, len(sanitized))
	for i, message := range sanitized {
		original[i] = cloneProviderMessage(message)
	}
	_, items, err := normalizeOpenAIResponsesInput(sanitized)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sanitized, original) {
		t.Fatal("Responses normalization mutated source messages")
	}
	want := make([]map[string]any, 0)
	for i, message := range calls {
		if (!merged || i == 0) && message.ReasoningSignature != "" && message.ReasoningSignatureSource == ReasoningSignatureSourceOpenAIResponses {
			reasoning := map[string]any{"type": "reasoning", "encrypted_content": message.ReasoningSignature, "summary": []any{}}
			if message.OpenAIResponsesReasoningID != "" {
				reasoning["id"] = message.OpenAIResponsesReasoningID
			}
			if message.OpenAIResponsesReasoningStatus != "" {
				reasoning["status"] = message.OpenAIResponsesReasoningStatus
			}
			if len(message.OpenAIResponsesReasoningSummary) > 0 {
				reasoning["summary"] = message.OpenAIResponsesReasoningSummary
			}
			want = append(want, reasoning)
		}
		for _, call := range message.ToolCalls {
			want = append(want, map[string]any{
				"type": "function_call", "call_id": call.ID, "name": call.Function.Name,
				"arguments": call.Function.Arguments, "status": "completed",
			})
		}
	}
	for _, message := range calls {
		for _, call := range message.ToolCalls {
			want = append(want, map[string]any{"type": "function_call_output", "call_id": call.ID, "output": "result-" + call.ID})
		}
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("Responses replay changed metadata or order:\ngot: %#v\nwant: %#v", items, want)
	}
}

func TestSanitizeProviderMessagesReasoningMetadataCompatibility(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Message)
		merge  bool
	}{
		{"different ciphertext", func(m *Message) { m.ReasoningSignature = "ciphertext-b" }, false},
		{"different id", func(m *Message) { m.OpenAIResponsesReasoningID = "rs_b" }, false},
		{"different status", func(m *Message) { m.OpenAIResponsesReasoningStatus = "incomplete" }, false},
		{"different summary", func(m *Message) {
			m.OpenAIResponsesReasoningSummary = json.RawMessage(`[{"type":"summary_text","text":"second"}]`)
		}, false},
		{"different source", func(m *Message) { m.ReasoningSignatureSource = "anthropic" }, false},
		{"missing ciphertext", func(m *Message) { m.ReasoningSignature = "" }, false},
		{"missing id", func(m *Message) { m.OpenAIResponsesReasoningID = "" }, false},
		{"missing status", func(m *Message) { m.OpenAIResponsesReasoningStatus = "" }, false},
		{"missing summary", func(m *Message) { m.OpenAIResponsesReasoningSummary = nil }, false},
		{"missing source", func(m *Message) { m.ReasoningSignatureSource = "" }, false},
		{"all metadata missing", func(m *Message) {
			m.ReasoningSignature, m.ReasoningSignatureSource = "", ""
			m.OpenAIResponsesReasoningID, m.OpenAIResponsesReasoningStatus = "", ""
			m.OpenAIResponsesReasoningSummary = nil
		}, false},
		{"identical metadata", func(*Message) {}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				left, right := routerReasoningToolCall("call_a"), routerReasoningToolCall("call_b")
				if reverse {
					tc.change(&left)
				} else {
					tc.change(&right)
				}
				input := []Message{left, right, routerToolResult("call_a"), routerToolResult("call_b")}
				got := assertRouterSanitationStable(t, input)
				if tc.merge {
					if len(got) != 3 || len(got[0].ToolCalls) != 2 {
						t.Fatalf("compatible messages did not merge: %#v", got)
					}
				} else if !reflect.DeepEqual(got, input) {
					t.Fatalf("incompatible messages changed: %#v", got)
				}
				assertRouterResponsesReplay(t, got, []Message{left, right}, tc.merge)
			}
		})
	}
	t.Run("legacy unsigned tool calls", func(t *testing.T) {
		left, right := routerReasoningToolCall("call_a"), routerReasoningToolCall("call_b")
		for _, m := range []*Message{&left, &right} {
			m.ReasoningSignature, m.ReasoningSignatureSource = "", ""
			m.OpenAIResponsesReasoningID, m.OpenAIResponsesReasoningStatus = "", ""
			m.OpenAIResponsesReasoningSummary = nil
		}
		got := assertRouterSanitationStable(t, []Message{left, right, routerToolResult("call_a"), routerToolResult("call_b")})
		if len(got) != 3 || len(got[0].ToolCalls) != 2 {
			t.Fatalf("unsigned messages did not merge: %#v", got)
		}
		assertRouterResponsesReplay(t, got, []Message{left, right}, true)
	})
}

func TestProviderToolResponseWindowGroupsAndIsolatesPasses(t *testing.T) {
	left, right := routerReasoningToolCall("call_a"), routerReasoningToolCall("call_b")
	right.ReasoningSignature = "ciphertext-b"
	text := Message{Role: "assistant", Content: "Reading both files."}
	input := []Message{left, text, right, routerToolResult("call_a"), text, routerToolResult("call_b"), left, routerToolResult("call_a")}
	for index, want := range map[int]int{0: 6, 2: 6, 6: 8} {
		if got := providerToolResponseWindowEnd(input, index); got != want {
			t.Fatalf("window(%d)=%d want %d", index, got, want)
		}
	}
	got := assertRouterSanitationStable(t, input)
	if !reflect.DeepEqual(got, input) {
		t.Fatalf("valid grouped calls/text/results pruned or reordered: %#v", got)
	}
	_, items, err := normalizeOpenAIResponsesInput(got[:6])
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []string{"reasoning", "function_call", "", "reasoning", "function_call", "function_call_output", "", "function_call_output"}
	if len(items) != len(wantTypes) {
		t.Fatalf("interleaved replay count=%d want %d", len(items), len(wantTypes))
	}
	withoutText := make([]map[string]any, 0, 6)
	for i, item := range items {
		typeName, _ := item["type"].(string)
		if typeName != wantTypes[i] {
			t.Fatalf("interleaved replay item %d=%#v", i, item)
		}
		if typeName == "" {
			if item["role"] != "assistant" {
				t.Fatalf("interleaved text role=%#v", item)
			}
		} else {
			withoutText = append(withoutText, item)
		}
	}
	plain := []Message{got[0], got[2], got[3], got[5]}
	assertRouterResponsesReplay(t, plain, []Message{left, right}, false)
	_, plainItems, err := normalizeOpenAIResponsesInput(plain)
	if err != nil || !reflect.DeepEqual(withoutText, plainItems) {
		t.Fatalf("interleaved text changed reasoning/calls/results: %#v err=%v", items, err)
	}
	for _, separator := range []Message{routerToolResult("boundary"), {Role: "user", Content: "next turn"}} {
		// Reusing an ID in a later valid pass must not revive an earlier orphan.
		orphan := routerReasoningToolCall("call_a")
		input := []Message{orphan, separator, right, routerToolResult("call_b"), left, routerToolResult("call_a")}
		got := assertRouterSanitationStable(t, input)
		want := input[2:]
		if separator.Role == "user" {
			want = input[1:]
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("cross-pass orphan survived: got=%#v want=%#v", got, want)
		}
	}
}

func TestSanitizeProviderMessagesDistinctReasoningLaterPassPreservesPrefix(t *testing.T) {
	left, right := routerReasoningToolCall("call_a"), routerReasoningToolCall("call_b")
	right.ReasoningSignature = "ciphertext-b"
	right.OpenAIResponsesReasoningID = "rs_b"
	right.OpenAIResponsesReasoningStatus = "incomplete"
	right.OpenAIResponsesReasoningSummary = json.RawMessage(`[{"type":"summary_text","text":"second"}]`)
	stableInput := []Message{{Role: "user", Content: "read files"}, left, routerToolResult("call_a")}
	stable := assertRouterSanitationStable(t, stableInput)
	full := assertRouterSanitationStable(t, append(append([]Message(nil), stableInput...), right, routerToolResult("call_b")))
	if ok, reason := providerMessagesHaveStablePrefix(full, stable); !ok {
		t.Fatalf("stable message prefix changed: %s", reason)
	}
	_, prefix, err := normalizeOpenAIResponsesInput(stable)
	if err != nil {
		t.Fatal(err)
	}
	_, all, err := normalizeOpenAIResponsesInput(full)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < len(prefix) || !reflect.DeepEqual(all[:len(prefix)], prefix) {
		t.Fatalf("Responses prefix changed: stable=%#v full=%#v", prefix, all)
	}
	assertRouterResponsesReplay(t, full[3:], []Message{right}, false)
}

func TestSanitizeProviderMessagesOrphanReasoningBarrier(t *testing.T) {
	orphan := routerReasoningToolCall("orphan")
	valid := routerReasoningToolCall("call_a")
	valid.ReasoningSignature = ""
	valid.ReasoningSignatureSource = ""
	valid.OpenAIResponsesReasoningID = ""
	valid.OpenAIResponsesReasoningStatus = ""
	valid.OpenAIResponsesReasoningSummary = nil
	text := Message{Role: "assistant", Content: "Read the file next."}
	got := assertRouterSanitationStable(t, []Message{text, orphan, valid, routerToolResult("call_a")})
	if len(got) != 2 || got[0].Content != text.Content || len(got[0].ToolCalls) != 1 || got[0].ToolCalls[0].ID != "call_a" {
		t.Fatalf("orphan barrier did not normalize in one pass: %#v", got)
	}
	// An orphan ID reused after a real result boundary must never be revived
	// when removing the barrier makes unsigned assistant messages adjacent.
	orphan.ToolCalls[0].ID = "call_later"
	later := cloneProviderMessage(valid)
	later.ToolCalls[0].ID = "call_later"
	got = assertRouterSanitationStable(t, []Message{text, orphan, valid, routerToolResult("call_a"), later, routerToolResult("call_later")})
	if len(got) != 4 || len(got[0].ToolCalls) != 1 || got[0].ToolCalls[0].ID != "call_a" || got[2].ToolCalls[0].ID != "call_later" {
		t.Fatalf("orphan ID was revived across passes: %#v", got)
	}
}
