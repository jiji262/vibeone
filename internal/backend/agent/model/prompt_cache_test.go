package modeladapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"cursor/internal/modelchannel"
	"cursor/internal/promptcache"
	legacyruntime "cursor/internal/runtime"
)

func TestOpenAIPromptCacheKeyUsesSharedCapabilitiesAndPolicy(t *testing.T) {
	for _, tc := range []struct {
		model, mode, conversation string
		want                      string
	}{
		{"gpt-4o", "auto", "conversation-a", "cursor:conversation-a"},
		{"gpt-4.1", "auto", "conversation-a", "cursor:conversation-a"},
		{"gpt-5", "auto", "conversation-a", "cursor:conversation-a"},
		{"gpt-6.1-sol", "auto", "conversation-a", "cursor:conversation-a"},
		{"o3", "auto", "conversation-a", "cursor:conversation-a"},
		{"o3-mini", "implicit", "conversation-a", "cursor:conversation-a"},
		{" o4-mini ", "hybrid", "conversation-a", "cursor:conversation-a"},
		{"o3", "off", "conversation-a", ""},
		{"gpt-6.1-sol", "off", "conversation-a", ""},
		{"grok-composer-2.5-fast", "auto", "conversation-a", ""},
		{"unknown-gpt-alias", "auto", "conversation-a", ""},
		{"gpt-4o", "auto", "", ""},
		{"o3", "auto", "conversation-b", "cursor:conversation-b"},
	} {
		t.Run(tc.model+"/"+tc.mode+"/"+tc.conversation, func(t *testing.T) {
			for _, endpoint := range []string{modelchannel.OpenAIEndpointChatCompletions, modelchannel.OpenAIEndpointResponses} {
				req := StreamRequest{ConversationID: tc.conversation, OpenAIEndpoint: endpoint, PromptCacheMode: tc.mode}
				if got := openAIPromptCacheKey(req, tc.model); got != tc.want {
					t.Fatalf("generated key = %q, want %q", got, tc.want)
				}
				body := map[string]any{"model": tc.model}
				if endpoint == modelchannel.OpenAIEndpointResponses {
					finalizeOpenAIResponsesPromptCache(body, req, tc.model, "https://relay.example/v1", "", nil)
				} else {
					finalizeOpenAIChatPromptCache(body, req, tc.model, "https://relay.example/v1")
				}
				got, _ := body["prompt_cache_key"].(string)
				if got != tc.want {
					t.Fatalf("%s finalized key = %q, want %q", endpoint, got, tc.want)
				}
				if _, ok := body["prompt_cache_options"]; ok {
					t.Fatal("compatible endpoint must not receive unverified TTL options")
				}
			}
		})
	}
	first := StreamRequest{ConversationID: "conversation-a", RequestID: "request-1", ModelCallID: "call-1"}
	later := first
	later.RequestID, later.ModelCallID = "request-2", "call-2"
	if openAIPromptCacheKey(first, "o3") != openAIPromptCacheKey(later, "o3") {
		t.Fatal("per-request identifiers changed the conversation cache key")
	}
}

func TestOpenAIPromptCacheKeyOverrideUsesEffectiveModel(t *testing.T) {
	req := StreamRequest{ConversationID: "conversation-a"}
	body := map[string]any{"model": "o3", "prompt_cache_key": "explicit-stable-key"}
	applyOpenAIPromptCacheKeyOverride(body, req, "unsupported-model")
	if body["prompt_cache_key"] != "explicit-stable-key" {
		t.Fatalf("supported final model lost explicit key: %#v", body)
	}
	body["model"] = "unsupported-model"
	applyOpenAIPromptCacheKeyOverride(body, req, "o3")
	if _, ok := body["prompt_cache_key"]; ok {
		t.Fatalf("unsupported final model retained key: %#v", body)
	}
	body = map[string]any{"model": "o3", "prompt_cache_key": "explicit-stable-key"}
	req.PromptCacheMode = "off"
	applyOpenAIPromptCacheKeyOverride(body, req, "o3")
	if _, ok := body["prompt_cache_key"]; ok {
		t.Fatalf("cache off retained explicit key: %#v", body)
	}
}

func TestFinalizeOpenAIResponsesPromptCacheHybridMarksVerifiedStableBlock(t *testing.T) {
	fullMessages := []Message{
		{Role: "system", Content: "stable instructions"},
		{Role: "user", Content: "historical request"},
		{Role: "assistant", Content: "historical answer"},
		{Role: "user", Content: "current request"},
	}
	stableMessages := fullMessages[:3]
	instructions, input, err := normalizeOpenAIResponsesInput(fullMessages)
	if err != nil {
		t.Fatalf("normalize full input: %v", err)
	}
	stableInstructions, stableInput, err := normalizeOpenAIResponsesInput(stableMessages)
	if err != nil {
		t.Fatalf("normalize stable input: %v", err)
	}
	body, err := requestBodyToMap(openAIResponsesRequestBody{
		Model:        "gpt-5.6-sol",
		Instructions: instructions,
		Input:        input,
		Stream:       true,
		Store:        false,
	})
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	req := StreamRequest{
		ConversationID:    "conversation-1",
		ResolvedChannelID: "channel-1",
		OpenAIEndpoint:    modelchannel.OpenAIEndpointResponses,
		PromptCacheMode:   "auto",
		RequestKnobs:      map[string]any{},
	}
	frontier := finalizeOpenAIResponsesPromptCache(body, req, "gpt-5.6-sol", "https://api.openai.com/v1", stableInstructions, stableInput)

	options, ok := body["prompt_cache_options"].(map[string]any)
	if !ok || options["mode"] != "implicit" || options["ttl"] != "30m" {
		t.Fatalf("prompt_cache_options = %#v", body["prompt_cache_options"])
	}
	if body["prompt_cache_key"] != "cursor:conversation-1" {
		t.Fatalf("prompt_cache_key = %#v", body["prompt_cache_key"])
	}
	if frontier.FrontierPath != "input[1].content[0]" || frontier.BreakpointCount != 1 {
		t.Fatalf("frontier = %#v", frontier)
	}
	items := body["input"].([]any)
	stableItem := items[1].(map[string]any)
	stableBlock := stableItem["content"].([]any)[0].(map[string]any)
	if _, ok := stableBlock["prompt_cache_breakpoint"].(map[string]any); !ok {
		t.Fatalf("stable block has no explicit breakpoint: %#v", stableBlock)
	}
	policy := req.RequestKnobs["prompt_cache_policy"].(map[string]any)
	if policy["mode"] != "hybrid" || policy["explicit_reason"] != "verified" {
		t.Fatalf("policy diagnostics = %#v", policy)
	}
}

func TestFinalizeOpenAIResponsesPromptCacheDetectsPreviousStableFrontier(t *testing.T) {
	firstMessages := []Message{
		{Role: "system", Content: "instructions"},
		{Role: "user", Content: "request one"},
	}
	secondMessages := append(append([]Message(nil), firstMessages...), Message{Role: "user", Content: "request two"})
	firstBody, firstStableInstructions, firstStableInput := openAICacheBodyForTest(t, firstMessages, firstMessages)
	firstReq := StreamRequest{
		ConversationID:    "conversation-1",
		ResolvedChannelID: "channel-1",
		OpenAIEndpoint:    modelchannel.OpenAIEndpointResponses,
		PromptCacheMode:   "hybrid",
		RequestKnobs:      map[string]any{},
	}
	firstFrontier := finalizeOpenAIResponsesPromptCache(firstBody, firstReq, "gpt-5.6", "https://api.openai.com/v1", firstStableInstructions, firstStableInput)
	firstDiagnostics := firstReq.RequestKnobs["cache_frontier"].(map[string]any)

	secondBody, secondStableInstructions, secondStableInput := openAICacheBodyForTest(t, secondMessages, firstMessages)
	secondReq := firstReq
	secondReq.RequestKnobs = map[string]any{
		"previous_cache_frontier_hash": firstFrontier.FrontierHash,
		"previous_cache_frontier": map[string]any{
			"frontier_hash":   firstFrontier.FrontierHash,
			"frontier_path":   firstFrontier.FrontierPath,
			"cache_domain_id": firstDiagnostics["cache_domain_id"],
		},
	}
	secondFrontier := finalizeOpenAIResponsesPromptCache(secondBody, secondReq, "gpt-5.6", "https://api.openai.com/v1", secondStableInstructions, secondStableInput)
	if !secondFrontier.PreviousFrontierMatched || !secondFrontier.ExpectedCacheRead || secondFrontier.ResetReason != "" {
		t.Fatalf("second frontier = %#v diagnostics=%#v", secondFrontier, secondReq.RequestKnobs["cache_frontier"])
	}
}

func TestFinalizeOpenAIResponsesPromptCachePolicyChangeIsNotExpectedHit(t *testing.T) {
	firstMessages := []Message{
		{Role: "system", Content: "instructions"},
		{Role: "user", Content: "request one"},
	}
	secondMessages := append(append([]Message(nil), firstMessages...), Message{Role: "user", Content: "request two"})
	firstBody, firstStableInstructions, firstStableInput := openAICacheBodyForTest(t, firstMessages, firstMessages)
	firstReq := StreamRequest{
		ConversationID:    "conversation-1",
		ResolvedChannelID: "channel-1",
		OpenAIEndpoint:    modelchannel.OpenAIEndpointResponses,
		PromptCacheMode:   "hybrid",
		RequestKnobs:      map[string]any{},
	}
	firstFrontier := finalizeOpenAIResponsesPromptCache(firstBody, firstReq, "gpt-5.6", "https://api.openai.com/v1", firstStableInstructions, firstStableInput)
	firstDiagnostics := firstReq.RequestKnobs["cache_frontier"].(map[string]any)

	secondBody, secondStableInstructions, secondStableInput := openAICacheBodyForTest(t, secondMessages, firstMessages)
	secondReq := firstReq
	secondReq.PromptCacheMode = "implicit"
	secondReq.RequestKnobs = map[string]any{
		"previous_cache_frontier_hash": firstFrontier.FrontierHash,
		"previous_cache_frontier": map[string]any{
			"frontier_hash":       firstFrontier.FrontierHash,
			"frontier_path":       firstFrontier.FrontierPath,
			"cache_domain_id":     firstDiagnostics["cache_domain_id"],
			"cache_route_id":      firstDiagnostics["cache_route_id"],
			"cache_policy":        firstDiagnostics["cache_policy"],
			"resolved_channel_id": firstDiagnostics["resolved_channel_id"],
			"provider":            firstDiagnostics["provider"],
			"endpoint":            firstDiagnostics["endpoint"],
			"model":               firstDiagnostics["resolved_model_id"],
		},
	}
	secondFrontier := finalizeOpenAIResponsesPromptCache(secondBody, secondReq, "gpt-5.6", "https://api.openai.com/v1", secondStableInstructions, secondStableInput)
	if !secondFrontier.PreviousFrontierMatched || secondFrontier.ExpectedCacheRead || secondFrontier.ResetReason != "cache_policy_changed" {
		t.Fatalf("policy-change frontier = %#v diagnostics=%#v", secondFrontier, secondReq.RequestKnobs["cache_frontier"])
	}
}

func TestFinalizeOpenAIResponsesPromptCacheAutoFallsBackOnCompatibleEndpoint(t *testing.T) {
	messages := []Message{{Role: "user", Content: "request"}}
	body, stableInstructions, stableInput := openAICacheBodyForTest(t, messages, messages)
	req := StreamRequest{
		ConversationID:    "conversation-1",
		ResolvedChannelID: "channel-1",
		OpenAIEndpoint:    modelchannel.OpenAIEndpointResponses,
		PromptCacheMode:   "auto",
		RequestKnobs:      map[string]any{},
	}
	frontier := finalizeOpenAIResponsesPromptCache(body, req, "gpt-5.6", "https://relay.example/v1", stableInstructions, stableInput)
	if _, ok := body["prompt_cache_options"]; ok {
		t.Fatalf("compatible endpoint received GPT-5.6-only options: %#v", body)
	}
	items := body["input"].([]any)
	block := items[0].(map[string]any)["content"].([]any)[0].(map[string]any)
	if _, ok := block["prompt_cache_breakpoint"]; ok {
		t.Fatalf("compatible endpoint received explicit breakpoint: %#v", block)
	}
	policy := req.RequestKnobs["prompt_cache_policy"].(map[string]any)
	if policy["mode"] != "implicit" || frontier.BreakpointCount != 0 {
		t.Fatalf("policy=%#v frontier=%#v", policy, frontier)
	}
}

func TestFinalizeOpenAIResponsesPromptCacheExplicitOverrideEnablesCompatibleEndpoint(t *testing.T) {
	messages := []Message{{Role: "user", Content: "request"}}
	body, stableInstructions, stableInput := openAICacheBodyForTest(t, messages, messages)
	req := StreamRequest{
		ConversationID:    "conversation-1",
		ResolvedChannelID: "channel-1",
		OpenAIEndpoint:    modelchannel.OpenAIEndpointResponses,
		PromptCacheMode:   "hybrid",
		RequestKnobs:      map[string]any{},
	}
	frontier := finalizeOpenAIResponsesPromptCache(body, req, "gpt-5.6", "https://relay.example/v1", stableInstructions, stableInput)
	options, ok := body["prompt_cache_options"].(map[string]any)
	if !ok || options["mode"] != "implicit" || options["ttl"] != "30m" {
		t.Fatalf("explicit compatible override options = %#v", body["prompt_cache_options"])
	}
	if frontier.BreakpointCount != 1 || frontier.FrontierPath == "" {
		t.Fatalf("explicit compatible override frontier = %#v", frontier)
	}
	policy := req.RequestKnobs["prompt_cache_policy"].(map[string]any)
	if policy["mode"] != "hybrid" || policy["explicit_reason"] != "verified" {
		t.Fatalf("explicit compatible override policy = %#v", policy)
	}
}

func TestOpenAIResponsesFrontierHashIncludesFinalRequestKnobs(t *testing.T) {
	firstMessages := []Message{{Role: "user", Content: "request one"}}
	secondMessages := append(append([]Message(nil), firstMessages...), Message{Role: "user", Content: "request two"})
	firstBody, firstStableInstructions, firstStableInput := openAICacheBodyForTest(t, firstMessages, firstMessages)
	applyCacheHashTestKnobs(firstBody)
	firstReq := StreamRequest{
		ConversationID:    "conversation-1",
		ResolvedChannelID: "channel-1",
		OpenAIEndpoint:    modelchannel.OpenAIEndpointResponses,
		PromptCacheMode:   "hybrid",
		RequestKnobs:      map[string]any{},
	}
	firstFrontier := finalizeOpenAIResponsesPromptCache(firstBody, firstReq, "gpt-5.6", "https://api.openai.com/v1", firstStableInstructions, firstStableInput)
	firstDiagnostics := firstReq.RequestKnobs["cache_frontier"].(map[string]any)

	tests := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{name: "tools", mutate: func(body map[string]any) { body["tools"] = []any{map[string]any{"type": "function", "name": "Write"}} }},
		{name: "thinking", mutate: func(body map[string]any) { body["reasoning"] = map[string]any{"effort": "high"} }},
		{name: "tool choice", mutate: func(body map[string]any) { body["tool_choice"] = "required" }},
		{name: "extra params", mutate: func(body map[string]any) { body["temperature"] = 0.9 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			secondBody, stableInstructions, stableInput := openAICacheBodyForTest(t, secondMessages, firstMessages)
			applyCacheHashTestKnobs(secondBody)
			test.mutate(secondBody)
			secondReq := firstReq
			secondReq.RequestKnobs = map[string]any{
				"previous_cache_frontier_hash": firstFrontier.FrontierHash,
				"previous_cache_frontier": map[string]any{
					"frontier_hash":       firstFrontier.FrontierHash,
					"frontier_path":       firstFrontier.FrontierPath,
					"cache_domain_id":     firstDiagnostics["cache_domain_id"],
					"cache_route_id":      firstDiagnostics["cache_route_id"],
					"cache_policy":        firstDiagnostics["cache_policy"],
					"resolved_channel_id": firstDiagnostics["resolved_channel_id"],
					"provider":            firstDiagnostics["provider"],
					"endpoint":            firstDiagnostics["endpoint"],
					"model":               firstDiagnostics["resolved_model_id"],
				},
			}
			frontier := finalizeOpenAIResponsesPromptCache(secondBody, secondReq, "gpt-5.6", "https://api.openai.com/v1", stableInstructions, stableInput)
			if frontier.PreviousFrontierMatched || frontier.ExpectedCacheRead || frontier.ResetReason != "stable_prefix_changed" {
				t.Fatalf("frontier = %#v diagnostics=%#v", frontier, secondReq.RequestKnobs["cache_frontier"])
			}
		})
	}
}

func applyCacheHashTestKnobs(body map[string]any) {
	body["tools"] = []any{map[string]any{"type": "function", "name": "Read"}}
	body["reasoning"] = map[string]any{"effort": "medium"}
	body["tool_choice"] = "auto"
	body["temperature"] = 0.2
}

func TestProviderMessagesHaveStablePrefixRejectsCrossBoundaryRewrite(t *testing.T) {
	first := Message{Role: "assistant", ToolCalls: []ToolCallDescriptor{{
		ID: "first", Type: "function", Function: ToolCallFunctionShape{Name: "Read", Arguments: `{}`},
	}}}
	second := Message{Role: "assistant", ToolCalls: []ToolCallDescriptor{{
		ID: "second", Type: "function", Function: ToolCallFunctionShape{Name: "Grep", Arguments: `{}`},
	}}}
	full := sanitizeProviderMessages([]Message{
		first,
		second,
		{Role: "tool", ToolCallID: "first", Name: "Read", Content: "one"},
		{Role: "tool", ToolCallID: "second", Name: "Grep", Content: "two"},
	})
	stable := sanitizeProviderMessages([]Message{first})
	if ok, reason := providerMessagesHaveStablePrefix(full, stable); ok || reason == "verified" {
		t.Fatalf("prefix result ok=%v reason=%q full=%#v stable=%#v", ok, reason, full, stable)
	}
}

func TestAnthropicImagePlacementRequiresExplicitRelocation(t *testing.T) {
	if shouldRelocateAnthropicImages("auto") || shouldRelocateAnthropicImages("preserve") {
		t.Fatal("auto/preserve must keep historical images in place")
	}
	if !shouldRelocateAnthropicImages("relocate-last-user") {
		t.Fatal("explicit relocation override was ignored")
	}
}

func TestAnthropicFinalStablePrefixRejectsRelocatedImages(t *testing.T) {
	imageMessage := Message{
		Role: "user",
		ContentParts: []ContentPart{
			{Type: "text", Text: "historical image"},
			{Type: "image", Image: &ImageContent{MIMEType: "image/png", Data: []byte("image")}},
		},
	}
	stableSource := []Message{imageMessage}
	fullSource := append(append([]Message(nil), stableSource...), Message{Role: "user", Content: "current"})
	_, stableMessages, err := normalizeAnthropicProviderMessages(stableSource, false, true)
	if err != nil {
		t.Fatalf("normalize stable anthropic messages: %v", err)
	}
	_, fullMessages, err := normalizeAnthropicProviderMessages(fullSource, false, true)
	if err != nil {
		t.Fatalf("normalize full anthropic messages: %v", err)
	}
	count, reason := anthropicFinalStableMessageCount(map[string]any{"messages": fullMessages}, stableMessages)
	if count != 0 || reason != "provider_message_mismatch_at_0" {
		t.Fatalf("stable count=%d reason=%q stable=%#v full=%#v", count, reason, stableMessages, fullMessages)
	}
}

func TestAnthropicCanonicalPrefixHashTrimsToolsAndSystemExactly(t *testing.T) {
	body := map[string]any{
		"model":      "claude-sonnet-5",
		"max_tokens": 1024,
		"thinking":   map[string]any{"type": "adaptive"},
		"tools": []any{
			map[string]any{"name": "Read", "input_schema": map[string]any{"type": "object"}},
			map[string]any{"name": "Write", "input_schema": map[string]any{"type": "object"}},
		},
		"system": []any{
			map[string]any{"type": "text", "text": "first system"},
			map[string]any{"type": "text", "text": "second system"},
		},
		"messages": []any{map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "text", "text": "request"}},
		}},
	}

	toolHash := anthropicCanonicalPrefixHash(body, "tools[0]")
	toolTailChanged := cloneRequestBodyOverride(body)
	toolTailChanged["tools"].([]any)[1].(map[string]any)["name"] = "Grep"
	toolTailChanged["system"].([]any)[0].(map[string]any)["text"] = "changed after tool frontier"
	if got := anthropicCanonicalPrefixHash(toolTailChanged, "tools[0]"); got != toolHash {
		t.Fatalf("tool frontier included content after tools[0]: got=%s want=%s", got, toolHash)
	}
	toolPrefixChanged := cloneRequestBodyOverride(body)
	toolPrefixChanged["tools"].([]any)[0].(map[string]any)["name"] = "Grep"
	if got := anthropicCanonicalPrefixHash(toolPrefixChanged, "tools[0]"); got == toolHash {
		t.Fatal("tool frontier ignored a change at tools[0]")
	}

	systemHash := anthropicCanonicalPrefixHash(body, "system[0]")
	systemTailChanged := cloneRequestBodyOverride(body)
	systemTailChanged["system"].([]any)[1].(map[string]any)["text"] = "changed second system"
	systemTailChanged["messages"].([]any)[0].(map[string]any)["role"] = "assistant"
	if got := anthropicCanonicalPrefixHash(systemTailChanged, "system[0]"); got != systemHash {
		t.Fatalf("system frontier included content after system[0]: got=%s want=%s", got, systemHash)
	}
	if got := anthropicCanonicalPrefixHash(body, "messages[99].content[0]"); got != "" {
		t.Fatalf("invalid frontier produced a hash: %s", got)
	}
}

func TestAnthropicFrontierHashIncludesFinalRequestKnobsAndImagePlacement(t *testing.T) {
	base := map[string]any{
		"model":       "claude-sonnet-5",
		"max_tokens":  4096,
		"stream":      true,
		"temperature": 0.2,
		"thinking":    map[string]any{"type": "adaptive"},
		"tool_choice": map[string]any{"type": "auto"},
		"tools":       []any{map[string]any{"name": "Read", "input_schema": map[string]any{"type": "object"}}},
		"system":      []any{map[string]any{"type": "text", "text": "system"}},
		"messages": []any{
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": "image-a"}},
				map[string]any{"type": "text", "text": "stable request"},
			}},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "dynamic request"}}},
		},
	}
	const frontierPath = "messages[0].content[1]"
	baseHash := anthropicCanonicalPrefixHash(base, frontierPath)
	if baseHash == "" {
		t.Fatal("base Anthropic frontier hash is empty")
	}
	tests := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{name: "model", mutate: func(body map[string]any) { body["model"] = "claude-opus-5" }},
		{name: "tools", mutate: func(body map[string]any) { body["tools"].([]any)[0].(map[string]any)["name"] = "Grep" }},
		{name: "system", mutate: func(body map[string]any) { body["system"].([]any)[0].(map[string]any)["text"] = "changed" }},
		{name: "thinking", mutate: func(body map[string]any) { body["thinking"] = map[string]any{"type": "disabled"} }},
		{name: "tool choice", mutate: func(body map[string]any) { body["tool_choice"] = map[string]any{"type": "any"} }},
		{name: "extra params", mutate: func(body map[string]any) { body["temperature"] = 0.9 }},
		{name: "image placement", mutate: func(body map[string]any) {
			content := body["messages"].([]any)[0].(map[string]any)["content"].([]any)
			content[0], content[1] = content[1], content[0]
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			changed := cloneRequestBodyOverride(base)
			test.mutate(changed)
			if got := anthropicCanonicalPrefixHash(changed, frontierPath); got == "" || got == baseHash {
				t.Fatalf("frontier hash did not change: got=%s base=%s body=%#v", got, baseHash, changed)
			}
		})
	}
	dynamicChanged := cloneRequestBodyOverride(base)
	dynamicChanged["messages"].([]any)[1].(map[string]any)["content"].([]any)[0].(map[string]any)["text"] = "new dynamic request"
	if got := anthropicCanonicalPrefixHash(dynamicChanged, frontierPath); got != baseHash {
		t.Fatalf("dynamic tail changed stable frontier: got=%s want=%s", got, baseHash)
	}
}

func TestAnthropicCacheFrontierRemainsStableAcrossSixToolPasses(t *testing.T) {
	messages := []Message{{
		Role: "user",
		ContentParts: []ContentPart{
			{Type: "image", Image: &ImageContent{MIMEType: "image/png", Data: []byte("image")}},
			{Type: "text", Text: "inspect the image"},
		},
	}}
	previousBody, previousFrontier, previousIdentity := anthropicCacheBodyForTest(t, messages, nil)
	for pass := 1; pass <= 6; pass++ {
		stableMessages := append([]Message(nil), messages...)
		callID := fmt.Sprintf("call-%d", pass)
		messages = append(messages,
			Message{
				Role:             "assistant",
				ReasoningContent: fmt.Sprintf("reasoning-%d", pass),
				ToolCalls: []ToolCallDescriptor{{
					ID: callID, Type: "function",
					Function: ToolCallFunctionShape{Name: "Read", Arguments: fmt.Sprintf(`{"path":"file-%d"}`, pass)},
				}},
			},
			Message{Role: "tool", Name: "Read", ToolCallID: callID, Content: fmt.Sprintf("result-%d", pass)},
		)
		body, frontier, identity := anthropicCacheBodyForTest(t, messages, stableMessages)

		wantPrefix := anthropicCanonicalPrefixBytesForTest(t, previousBody, previousFrontier.FrontierPath)
		gotPrefix := anthropicCanonicalPrefixBytesForTest(t, body, previousFrontier.FrontierPath)
		if !bytes.Equal(gotPrefix, wantPrefix) {
			t.Fatalf("pass %d changed the previous final provider prefix:\nwant=%s\ngot=%s", pass, wantPrefix, gotPrefix)
		}
		if got := anthropicCanonicalPrefixHash(body, previousFrontier.FrontierPath); got != previousFrontier.FrontierHash {
			t.Fatalf("pass %d previous frontier hash=%s want=%s", pass, got, previousFrontier.FrontierHash)
		}
		knobs := map[string]any{
			"previous_cache_frontier_hash": previousFrontier.FrontierHash,
			"previous_cache_frontier":      cacheIdentityMapForTest(previousFrontier, previousIdentity),
		}
		knobs = annotateAnthropicRequestKnobs(knobs, body, frontier, identity)
		diagnostics := knobs["cache_frontier"].(map[string]any)
		if diagnostics["previous_frontier_matched"] != true || diagnostics["expected_cache_read"] != true || diagnostics["reset_reason"] != "" {
			t.Fatalf("pass %d diagnostics = %#v", pass, diagnostics)
		}
		if frontier.BreakpointCount > 4 || frontier.BreakpointCount < 3 {
			t.Fatalf("pass %d breakpoint count = %d positions=%#v", pass, frontier.BreakpointCount, frontier.BreakpointPositions)
		}
		if got := countAnthropicCacheControlsForTest(body); got != frontier.BreakpointCount {
			t.Fatalf("pass %d marker count = %d diagnostics=%d body=%#v", pass, got, frontier.BreakpointCount, body)
		}
		previousBody, previousFrontier, previousIdentity = body, frontier, identity
	}
}

func anthropicCacheBodyForTest(t *testing.T, full []Message, stable []Message) (map[string]any, anthropicCacheFrontier, cacheIdentity) {
	t.Helper()
	systemParts, providerMessages, err := normalizeAnthropicProviderMessages(full, true, false)
	if err != nil {
		t.Fatalf("normalize full Anthropic messages: %v", err)
	}
	_, stableProviderMessages, err := normalizeAnthropicProviderMessages(stable, true, false)
	if err != nil {
		t.Fatalf("normalize stable Anthropic messages: %v", err)
	}
	body := map[string]any{
		"model":       "claude-sonnet-5",
		"messages":    providerMessages,
		"stream":      true,
		"max_tokens":  4096,
		"thinking":    map[string]any{"type": "adaptive"},
		"temperature": 0.2,
		"tools": []anthropicTool{{
			Name: "Read", InputSchema: map[string]any{"type": "object"},
		}},
	}
	if system := anthropicProviderSystemValue("https://api.anthropic.com", append(systemParts, "stable system")); system != nil {
		body["system"] = system
	}
	stableCount, reason := anthropicFinalStableMessageCount(body, stableProviderMessages)
	if len(stable) > 0 && (stableCount == 0 || reason != "verified") {
		t.Fatalf("stable Anthropic snapshot rejected: count=%d reason=%s", stableCount, reason)
	}
	frontier := buildAnthropicCacheFrontier(body, stableCount)
	body = cloneRequestBodyOverride(body)
	applyAnthropicCacheBreakpoints(body, frontier.BreakpointPositions)
	frontier = hashAnthropicCacheFrontier(body, frontier)
	identity := cacheIdentity{
		Provider: "anthropic", ChannelID: "channel-1", RouteID: "route-1",
		Endpoint: "/v1/messages", ModelID: "claude-sonnet-5", Policy: "explicit", DomainID: "domain-1",
	}
	return body, frontier, identity
}

func anthropicCanonicalPrefixBytesForTest(t *testing.T, body map[string]any, frontierPath string) []byte {
	t.Helper()
	prefix := cloneRequestBodyOverride(body)
	if !trimAnthropicBodyAfterFrontier(prefix, frontierPath) {
		t.Fatalf("trim Anthropic frontier %q", frontierPath)
	}
	clearAnthropicCacheControls(prefix)
	encoded, err := json.Marshal(prefix)
	if err != nil {
		t.Fatalf("marshal Anthropic prefix: %v", err)
	}
	return encoded
}

func cacheIdentityMapForTest(frontier anthropicCacheFrontier, identity cacheIdentity) map[string]any {
	return map[string]any{
		"frontier_hash":       frontier.FrontierHash,
		"frontier_path":       frontier.FrontierPath,
		"cache_domain_id":     identity.DomainID,
		"cache_route_id":      identity.RouteID,
		"cache_policy":        identity.Policy,
		"resolved_channel_id": identity.ChannelID,
		"provider":            identity.Provider,
		"endpoint":            identity.Endpoint,
		"model":               identity.ModelID,
	}
}

func TestFinalizeOpenAIResponsesPromptCacheUsesFinalOverriddenModel(t *testing.T) {
	messages := []Message{{Role: "user", Content: "request"}}
	body, stableInstructions, stableInput := openAICacheBodyForTest(t, messages, messages)
	body["model"] = "gpt-5.5"
	req := StreamRequest{
		ConversationID:    "conversation-1",
		ResolvedChannelID: "channel-1",
		OpenAIEndpoint:    modelchannel.OpenAIEndpointResponses,
		PromptCacheMode:   "auto",
		RequestKnobs:      map[string]any{},
	}
	frontier := finalizeOpenAIResponsesPromptCache(body, req, "gpt-5.6", "https://api.openai.com/v1", stableInstructions, stableInput)
	if _, ok := body["prompt_cache_options"]; ok {
		t.Fatalf("overridden legacy model received GPT-5.6 cache options: %#v", body)
	}
	if frontier.BreakpointCount != 0 {
		t.Fatalf("legacy model should keep an implicit frontier without explicit breakpoints: %#v", frontier)
	}
	diagnostics := req.RequestKnobs["cache_frontier"].(map[string]any)
	if diagnostics["resolved_model_id"] != "gpt-5.5" {
		t.Fatalf("resolved model diagnostics = %#v", diagnostics)
	}
	requestURL := OpenAIEndpointURL("https://api.openai.com/v1", modelchannel.OpenAIEndpointResponses)
	wantDomain := promptcache.DomainID("openai", "channel-1", "https://api.openai.com/v1", requestURL, "gpt-5.5")
	if diagnostics["cache_domain_id"] != wantDomain {
		t.Fatalf("cache domain = %v, want %s", diagnostics["cache_domain_id"], wantDomain)
	}
}

func TestCacheResetReasonClassifiesIdentityChanges(t *testing.T) {
	previous := cacheIdentity{
		Provider: "openai", ChannelID: "channel-a", RouteID: "route-a",
		Endpoint: "/v1/responses", ModelID: "gpt-5.6", Policy: "hybrid", DomainID: "domain-a",
	}
	tests := []struct {
		name     string
		mutate   func(*cacheIdentity)
		expected string
	}{
		{name: "endpoint", mutate: func(value *cacheIdentity) { value.Endpoint = "/v1/chat/completions" }, expected: "endpoint_changed"},
		{name: "model", mutate: func(value *cacheIdentity) { value.ModelID = "gpt-5.7" }, expected: "model_changed"},
		{name: "policy", mutate: func(value *cacheIdentity) { value.Policy = "implicit" }, expected: "cache_policy_changed"},
		{name: "route", mutate: func(value *cacheIdentity) { value.RouteID = "route-b" }, expected: "cache_route_changed"},
		{name: "channel", mutate: func(value *cacheIdentity) { value.ChannelID = "channel-b" }, expected: "channel_or_account_changed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			current := previous
			test.mutate(&current)
			if current.DomainID == previous.DomainID {
				current.DomainID = "domain-b"
			}
			if got := cacheResetReason("frontier", "input[0]", previous, current, "frontier"); got != test.expected {
				t.Fatalf("reset reason = %q, want %q", got, test.expected)
			}
		})
	}
}

func TestCacheDiagnosticsMergesActualHitOnlyFromObservedUsage(t *testing.T) {
	base := CacheDiagnostics{ExpectedCacheRead: true}
	if got := cacheDiagnosticsWithUsage(base, false, 100); got.ActualCacheRead {
		t.Fatalf("unknown cache-read presence became an actual hit: %#v", got)
	}
	if got := cacheDiagnosticsWithUsage(base, true, 0); got.ActualCacheRead {
		t.Fatalf("observed cache zero became an actual hit: %#v", got)
	}
	if got := cacheDiagnosticsWithUsage(base, true, 100); !got.ActualCacheRead || !got.ExpectedCacheRead {
		t.Fatalf("observed cache hit was not merged: %#v", got)
	}
}

type stickyTestResolver struct {
	channels  map[string]*legacyruntime.ResolvedChannel
	requested []string
}

func (resolver *stickyTestResolver) SelectChannelForModel(_ context.Context, model string) (*legacyruntime.ResolvedChannel, error) {
	resolver.requested = append(resolver.requested, model)
	return resolver.channels[model], nil
}

func (*stickyTestResolver) ProviderStreamIdleTimeout(context.Context) time.Duration { return 0 }

type stickyCaptureAdapter struct{ request StreamRequest }

func (adapter *stickyCaptureAdapter) Stream(_ context.Context, request StreamRequest, _ func(ModelEvent) error) error {
	adapter.request = request
	return nil
}

func TestRouterPrefersPreviousChannelForMetaAlias(t *testing.T) {
	previousChannel := &legacyruntime.ResolvedChannel{
		ID: "channel-a", Provider: "openai", BaseURL: "https://api.openai.com/v1", APIKey: "key-a", Model: "gpt-5.6",
	}
	fallbackChannel := &legacyruntime.ResolvedChannel{
		ID: "channel-b", Provider: "openai", BaseURL: "https://api.openai.com/v1", APIKey: "key-b", Model: "gpt-5.6",
	}
	resolver := &stickyTestResolver{channels: map[string]*legacyruntime.ResolvedChannel{
		"channel-a": previousChannel,
		"auto":      fallbackChannel,
	}}
	capture := &stickyCaptureAdapter{}
	router := &Router{openai: capture, anthropic: capture, resolver: resolver}
	knobs := map[string]any{
		"previous_cache_frontier": map[string]any{
			"resolved_channel_id": "channel-a",
			"model":               "gpt-5.6",
		},
	}
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "auto", RequestKnobs: knobs}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if capture.request.ResolvedChannelID != "channel-a" {
		t.Fatalf("resolved channel = %q, want previous channel", capture.request.ResolvedChannelID)
	}
	if len(resolver.requested) != 1 || resolver.requested[0] != "channel-a" {
		t.Fatalf("resolver requests = %#v", resolver.requested)
	}
	resolution := knobs["channel_resolution"].(map[string]any)
	if resolution["sticky"] != true || resolution["reason"] != "previous_cache_domain" {
		t.Fatalf("channel diagnostics = %#v", resolution)
	}
}

func TestRouterDoesNotOverrideExplicitChannelSelection(t *testing.T) {
	previousChannel := &legacyruntime.ResolvedChannel{
		ID: "channel-a", Provider: "openai", BaseURL: "https://api.openai.com/v1", APIKey: "key-a", Model: "gpt-5.6",
	}
	explicitChannel := &legacyruntime.ResolvedChannel{
		ID: "channel-b", Provider: "openai", BaseURL: "https://api.openai.com/v1", APIKey: "key-b", Model: "gpt-5.6",
	}
	resolver := &stickyTestResolver{channels: map[string]*legacyruntime.ResolvedChannel{
		"channel-a": previousChannel,
		"channel-b": explicitChannel,
	}}
	capture := &stickyCaptureAdapter{}
	router := &Router{openai: capture, anthropic: capture, resolver: resolver}
	knobs := map[string]any{
		"previous_cache_frontier": map[string]any{
			"resolved_channel_id": "channel-a",
			"model":               "gpt-5.6",
		},
	}
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "channel-b", RequestKnobs: knobs}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if capture.request.ResolvedChannelID != "channel-b" {
		t.Fatalf("explicit channel was overridden: %q", capture.request.ResolvedChannelID)
	}
	if len(resolver.requested) != 1 || resolver.requested[0] != "channel-b" {
		t.Fatalf("resolver requests = %#v", resolver.requested)
	}
	resolution := knobs["channel_resolution"].(map[string]any)
	if resolution["sticky"] != false || resolution["reason"] != "requested_model" {
		t.Fatalf("channel diagnostics = %#v", resolution)
	}
}

func openAICacheBodyForTest(t *testing.T, fullMessages []Message, stableMessages []Message) (map[string]any, string, []map[string]any) {
	t.Helper()
	instructions, input, err := normalizeOpenAIResponsesInput(fullMessages)
	if err != nil {
		t.Fatalf("normalize full input: %v", err)
	}
	stableInstructions, stableInput, err := normalizeOpenAIResponsesInput(stableMessages)
	if err != nil {
		t.Fatalf("normalize stable input: %v", err)
	}
	body, err := requestBodyToMap(openAIResponsesRequestBody{
		Model:        "gpt-5.6",
		Instructions: instructions,
		Input:        input,
		Stream:       true,
		Store:        false,
	})
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	return body, stableInstructions, stableInput
}
