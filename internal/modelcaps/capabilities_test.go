package modelcaps

import "testing"

func TestLookupExactAnthropicModel(t *testing.T) {
	capability := Lookup("anthropic", "claude-3-5-sonnet-20241022")
	if capability.ContextWindowTokens != 200_000 {
		t.Fatalf("context window = %d, want 200000", capability.ContextWindowTokens)
	}
	if capability.MaxOutputTokens != 8_192 {
		t.Fatalf("max output = %d, want 8192", capability.MaxOutputTokens)
	}
	if capability.ThinkingMode != ThinkingModeOptional {
		t.Fatalf("thinking mode = %q, want optional", capability.ThinkingMode)
	}
}

func TestLookupExactOpenAIModel(t *testing.T) {
	capability := Lookup("openai", "gpt-4.1")
	if capability.ContextWindowTokens != 1_047_576 {
		t.Fatalf("context window = %d, want 1047576", capability.ContextWindowTokens)
	}
	if capability.MaxOutputTokens != 32_768 {
		t.Fatalf("max output = %d, want 32768", capability.MaxOutputTokens)
	}
	if !capability.PromptCache.Implicit || capability.PromptCache.Explicit || capability.PromptCache.MinimumTokens != 2_048 {
		t.Fatalf("legacy prompt cache capability = %+v", capability.PromptCache)
	}
}

func TestLookupGPT56AndNewerSupportsExplicitPromptCache(t *testing.T) {
	for _, modelID := range []string{"gpt-5.6-sol", "gpt-5.7", "gpt-6", "gpt-6.1-preview"} {
		capability := Lookup("openai", modelID)
		if !capability.PromptCache.Implicit || !capability.PromptCache.Explicit || capability.PromptCache.MinimumTokens != 1_024 {
			t.Fatalf("%s prompt cache capability = %+v", modelID, capability.PromptCache)
		}
	}
	legacy := Lookup("openai", "gpt-5.5")
	if !legacy.PromptCache.Implicit || legacy.PromptCache.Explicit {
		t.Fatalf("GPT-5.5 prompt cache capability = %+v", legacy.PromptCache)
	}
}

func TestLookupFallsBackToLongestPrefix(t *testing.T) {
	cases := []struct {
		providerType        string
		modelID             string
		contextWindowTokens int
	}{
		{"anthropic", "claude-opus-5", 200_000},
		{"anthropic", "claude-sonnet-5", 200_000},
		{"anthropic", "claude-fable-5", 200_000},
		{"openai", "gpt-5.6-sol", 400_000},
		{"openai", "gpt-4.1-custom", 1_047_576},
	}
	for _, testCase := range cases {
		capability := Lookup(testCase.providerType, testCase.modelID)
		if capability.ContextWindowTokens != testCase.contextWindowTokens {
			t.Fatalf("%s context window = %d, want %d", testCase.modelID, capability.ContextWindowTokens, testCase.contextWindowTokens)
		}
	}
}

func TestLookupUnknownProviderOrModelReturnsZero(t *testing.T) {
	if capability := Lookup("gemini", "gemini-2.5-pro"); capability != (Capability{}) {
		t.Fatalf("unknown provider capability = %+v, want zero", capability)
	}
	if capability := Lookup("anthropic", "   "); capability != (Capability{}) {
		t.Fatalf("blank model capability = %+v, want zero", capability)
	}
	if capability := Lookup("openai", "llama-3-70b"); capability != (Capability{}) {
		t.Fatalf("unmatched model capability = %+v, want zero", capability)
	}
}

func TestResolveTokensPrefersConfiguredValue(t *testing.T) {
	if got := ResolveContextWindowTokens("anthropic", "claude-fable-5", 1_000_000); got != 1_000_000 {
		t.Fatalf("configured context window = %d, want 1000000", got)
	}
	if got := ResolveContextWindowTokens("anthropic", "claude-fable-5", 0); got != 200_000 {
		t.Fatalf("fallback context window = %d, want 200000", got)
	}
	if got := ResolveMaxOutputTokens("openai", "gpt-4o", 0); got != 16_384 {
		t.Fatalf("fallback max output = %d, want 16384", got)
	}
	if got := ResolveMaxOutputTokens("openai", "unknown-model", 0); got != 0 {
		t.Fatalf("unknown max output = %d, want 0", got)
	}
}

func TestAnthropicBetaHeaders(t *testing.T) {
	if headers := AnthropicBetaHeaders("claude-sonnet-4-5-20250929", 200_000); len(headers) != 0 {
		t.Fatalf("headers at default window = %v, want empty", headers)
	}
	headers := AnthropicBetaHeaders("claude-sonnet-4-5-20250929", 1_000_000)
	if len(headers) != 1 || headers[0] != AnthropicContext1MBetaHeader {
		t.Fatalf("headers = %v, want [%s]", headers, AnthropicContext1MBetaHeader)
	}
	if headers := AnthropicBetaHeaders("claude-3-5-sonnet-20241022", 1_000_000); len(headers) != 0 {
		t.Fatalf("headers for non-1M model = %v, want empty", headers)
	}
	if headers := AnthropicBetaHeaders("claude-fable-5", 1_000_000); len(headers) != 1 {
		t.Fatalf("headers for unknown model = %v, want 1M beta", headers)
	}
}

func TestAcceptsDisabledThinking(t *testing.T) {
	if !AcceptsDisabledThinking("anthropic", "claude-opus-4-5-20251101") {
		t.Fatal("official model should accept disabled thinking")
	}
	if !AcceptsDisabledThinking("anthropic", "claude-fable-5") {
		t.Fatal("unknown model should not be pre-blocked; runtime fallback handles rejection")
	}
}
