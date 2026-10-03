package providerusage

import (
	"testing"

	usagepkg "cursor/internal/usage"
)

func TestNormalizeOpenAISplitsCacheWriteFromOrdinaryInput(t *testing.T) {
	input, output, cached, write, reasoning := int64(100), int64(30), int64(20), int64(5), int64(10)
	wire := OpenAIUsage{
		InputTokens:   &input,
		OutputTokens:  &output,
		InputDetails:  OpenAIInputDetails{CachedTokens: &cached, CacheWriteTokens: &write},
		OutputDetails: OpenAIOutputDetails{ReasoningTokens: &reasoning},
	}
	tokens, err := NormalizeOpenAI(wire)
	if err != nil {
		t.Fatal(err)
	}
	assertKnown(t, "ordinary input", tokens.InputNonCached, 75)
	assertKnown(t, "cache read", tokens.InputCacheRead, 20)
	assertKnown(t, "cache write", tokens.InputCacheWrite, 5)
	assertKnown(t, "ordinary output", tokens.OutputNonReasoning, 20)
	assertKnown(t, "reasoning output", tokens.OutputReasoning, 10)
}

func TestNormalizeOpenAIPreservesMissingAndKnownZero(t *testing.T) {
	input, output, zero := int64(7), int64(2), int64(0)
	withoutDetails, err := NormalizeOpenAI(OpenAIUsage{InputTokens: &input, OutputTokens: &output})
	if err != nil {
		t.Fatal(err)
	}
	flat := Flatten(withoutDetails)
	if flat.CacheReadPresent || flat.CacheWritePresent {
		t.Fatalf("missing cache details became present: %#v", flat)
	}

	withZero, err := NormalizeOpenAI(OpenAIUsage{
		InputTokens:  &input,
		OutputTokens: &output,
		InputDetails: OpenAIInputDetails{CachedTokens: &zero, CacheWriteTokens: &zero},
	})
	if err != nil {
		t.Fatal(err)
	}
	flat = Flatten(withZero)
	if !flat.CacheReadPresent || !flat.CacheWritePresent || flat.CacheRead != 0 || flat.CacheWrite != 0 {
		t.Fatalf("known zero cache details lost: %#v", flat)
	}
}

func TestOpenAIUsageAccumulatorMergesPartialFieldsAndPreservesKnownZero(t *testing.T) {
	input, output, zero := int64(40), int64(6), int64(0)
	accumulator := OpenAIUsageAccumulator{}

	flat, err := accumulator.Apply(OpenAIUsage{
		InputTokens: &input,
		InputDetails: OpenAIInputDetails{
			CachedTokens:     &zero,
			CacheWriteTokens: &zero,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if flat.InputNonCached != 40 || !flat.CacheReadPresent || !flat.CacheWritePresent {
		t.Fatalf("initial partial usage = %#v", flat)
	}

	flat, err = accumulator.Apply(OpenAIUsage{OutputTokens: &output})
	if err != nil {
		t.Fatal(err)
	}
	if flat.InputNonCached != 40 || flat.OutputTotal != 6 || flat.CacheRead != 0 || flat.CacheWrite != 0 {
		t.Fatalf("merged partial usage = %#v", flat)
	}
	if !flat.UsagePresent || !flat.CacheReadPresent || !flat.CacheWritePresent {
		t.Fatalf("known-zero presence lost after missing fields: %#v", flat)
	}
}

func TestFlattenOpenAIUsagePreservesTotalOnlyPresence(t *testing.T) {
	total := int64(12)
	flat, err := FlattenOpenAIUsage(OpenAIUsage{TotalTokens: &total})
	if err != nil {
		t.Fatal(err)
	}
	if !flat.UsagePresent || flat.InputPresent || flat.OutputPresent || flat.CacheReadPresent || flat.CacheWritePresent {
		t.Fatalf("total-only usage presence = %#v", flat)
	}

	accumulator := OpenAIUsageAccumulator{}
	flat, err = accumulator.Apply(OpenAIUsage{TotalTokens: &total})
	if err != nil {
		t.Fatal(err)
	}
	if !flat.UsagePresent || flat.InputPresent || flat.OutputPresent {
		t.Fatalf("total-only accumulated presence = %#v", flat)
	}
}

func TestParseOpenAIReadsPromptAliases(t *testing.T) {
	parsed, err := ParseOpenAI([]byte(`{
		"id":"chat-1","model":"gpt-5.6-sol","choices":[{"finish_reason":"stop"}],
		"usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":5},"completion_tokens":30,"total_tokens":130}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	flat := Flatten(parsed.TokenUsage)
	if flat.InputNonCached != 75 || flat.CacheRead != 20 || flat.CacheWrite != 5 || flat.OutputPresent {
		t.Fatalf("unexpected normalized usage: %#v", flat)
	}
}

func TestNormalizeAnthropicPreservesCacheCreationBreakdown(t *testing.T) {
	input, output, read, total, five, one, zero := int64(11), int64(7), int64(3), int64(6), int64(4), int64(2), int64(0)
	wire := AnthropicUsage{InputTokens: &input, OutputTokens: &output, CacheReadInputTokens: &read, CacheCreationInputTokens: &total}
	wire.CacheCreation.FiveMinutes = &five
	wire.CacheCreation.OneHour = &one
	wire.OutputDetails.ThinkingTokens = &zero
	tokens, err := NormalizeAnthropic(wire)
	if err != nil {
		t.Fatal(err)
	}
	flat := Flatten(tokens)
	if flat.InputNonCached != 11 || flat.CacheRead != 3 || flat.CacheWrite != 6 || flat.OutputTotal != 7 {
		t.Fatalf("unexpected flat usage: %#v", flat)
	}
	if tokens.InputCacheWrite != nil {
		t.Fatalf("Anthropic TTL writes must not use generic write: %#v", tokens)
	}
}

func assertKnown(t *testing.T, label string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %d", label, got, want)
	}
}

var _ usagepkg.TokenUsage
