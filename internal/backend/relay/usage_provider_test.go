package relay

import (
	"reflect"
	"strings"
	"testing"

	"cursor/internal/usage"
)

func TestParseAnthropicUsagePreservesMetadataAndExclusiveTokens(t *testing.T) {
	payload := []byte(`{
		"id":"msg_123","model":"claude-opus-4-8","status":"completed",
		"billing_surface":"api","usage":{
			"input_tokens":11,"cache_read_input_tokens":3,
			"cache_creation_input_tokens":6,
			"cache_creation":{"ephemeral_5m_input_tokens":4,"ephemeral_1h_input_tokens":2},
			"output_tokens":7,"output_tokens_details":{"thinking_tokens":2},
			"service_tier":"standard","inference_geo":"us"
		}
	}`)

	got, err := ParseAnthropicUsage(payload)
	if err != nil {
		t.Fatal(err)
	}
	want := ProviderUsage{
		Provider: "anthropic", Model: "claude-opus-4-8", Status: "completed",
		RequestID: "msg_123", BillingSurface: "api", Region: "us", Tier: "standard",
		TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(11), InputCacheRead: usage.Int64(3),
			InputCacheWrite5m: usage.Int64(4), InputCacheWrite1h: usage.Int64(2),
			OutputNonReasoning: usage.Int64(5), OutputReasoning: usage.Int64(2),
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage = %#v, want %#v", got, want)
	}
}

func TestParseOpenAIResponsesStreamTerminalUsage(t *testing.T) {
	payload := []byte(`{
		"type":"response.completed","provider":"azure-openai",
		"billing_surface":"responses","region":"eastus",
		"response":{
			"id":"resp_123","model":"gpt-5.6-sol","status":"completed",
			"service_tier":"priority","usage":{
				"input_tokens":100,"input_tokens_details":{"cached_tokens":20},
				"output_tokens":30,"output_tokens_details":{"reasoning_tokens":10},
				"total_tokens":130
			}
		}
	}`)

	got, err := ParseOpenAIUsage(payload)
	if err != nil {
		t.Fatal(err)
	}
	want := ProviderUsage{
		Provider: "azure-openai", Model: "gpt-5.6-sol", Status: "completed",
		RequestID: "resp_123", BillingSurface: "responses", Region: "eastus", Tier: "priority",
		TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(80), InputCacheRead: usage.Int64(20),
			OutputNonReasoning: usage.Int64(20), OutputReasoning: usage.Int64(10),
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage = %#v, want %#v", got, want)
	}
}

func TestParseOpenAIChatPreservesGenericCacheWriteWithoutDoubleCounting(t *testing.T) {
	payload := []byte(`{
		"id":"chatcmpl_123","model":"route-model","service_tier":"flex",
		"choices":[{"finish_reason":"stop"}],
		"usage":{
			"prompt_tokens":100,
			"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":5},
			"completion_tokens":30,
			"completion_tokens_details":{"reasoning_tokens":10},
			"total_tokens":130
		}
	}`)

	got, err := ParseOpenAIUsage(payload)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "stop" || got.Tier != "flex" || got.RequestID != "chatcmpl_123" {
		t.Fatalf("metadata = %#v", got)
	}
	want := usage.TokenUsage{
		InputNonCached: usage.Int64(75), InputCacheRead: usage.Int64(20),
		InputCacheWrite: usage.Int64(5), OutputNonReasoning: usage.Int64(20),
		OutputReasoning: usage.Int64(10),
	}
	if !reflect.DeepEqual(got.TokenUsage, want) {
		t.Fatalf("tokens = %#v, want %#v", got.TokenUsage, want)
	}
}

func TestParseAnthropicStreamTerminalKeepsUnknownCacheTTL(t *testing.T) {
	payload := []byte(`{
		"type":"message_delta","request_id":"req_123",
		"delta":{"stop_reason":"max_tokens"},
		"usage":{
			"input_tokens":8,"cache_read_input_tokens":2,
			"cache_creation_input_tokens":5,
			"output_tokens":9,"output_tokens_details":{"thinking_tokens":3}
		}
	}`)

	got, err := ParseAnthropicUsage(payload)
	if err != nil {
		t.Fatal(err)
	}
	if got.RequestID != "req_123" || got.Status != "max_tokens" {
		t.Fatalf("metadata = %#v", got)
	}
	want := usage.TokenUsage{
		InputNonCached: usage.Int64(8), InputCacheRead: usage.Int64(2),
		InputCacheWriteUnknown: usage.Int64(5), OutputNonReasoning: usage.Int64(6),
		OutputReasoning: usage.Int64(3),
	}
	if !reflect.DeepEqual(got.TokenUsage, want) {
		t.Fatalf("tokens = %#v, want %#v", got.TokenUsage, want)
	}
}

func TestProviderUsageRejectsNegativeInconsistentAndOverflowCounts(t *testing.T) {
	tests := []struct {
		name    string
		parse   func([]byte) (ProviderUsage, error)
		payload string
	}{
		{"openai cached exceeds input", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":3,"input_tokens_details":{"cached_tokens":4},"output_tokens":0,"output_tokens_details":{"reasoning_tokens":0}}}`},
		{"openai reasoning exceeds output", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":0,"input_tokens_details":{"cached_tokens":0},"output_tokens":3,"output_tokens_details":{"reasoning_tokens":4}}}`},
		{"openai total mismatch", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":3,"input_tokens_details":{"cached_tokens":0},"output_tokens":2,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":6}}`},
		{"openai partial total mismatch", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":6,"total_tokens":5}}`},
		{"openai total aliases conflict", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":10,"prompt_tokens":11}}`},
		{"openai detail aliases conflict", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":2},"prompt_tokens_details":{"cached_tokens":3}}}`},
		{"anthropic cache breakdown mismatch", ParseAnthropicUsage, `{"id":"bad","usage":{"cache_creation_input_tokens":6,"cache_creation":{"ephemeral_5m_input_tokens":4,"ephemeral_1h_input_tokens":3}}}`},
		{"anthropic negative", ParseAnthropicUsage, `{"id":"bad","usage":{"input_tokens":-1}}`},
		{"anthropic negative reasoning", ParseAnthropicUsage, `{"id":"bad","usage":{"output_tokens":5,"output_tokens_details":{"thinking_tokens":-1}}}`},
		{"anthropic component overflow", ParseAnthropicUsage, `{"id":"bad","usage":{"input_tokens":9223372036854775807,"cache_read_input_tokens":1}}`},
		{"anthropic partial reasoning overflow", ParseAnthropicUsage, `{"id":"bad","usage":{"input_tokens":9223372036854775807,"output_tokens_details":{"thinking_tokens":1}}}`},
		{"openai component overflow", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":9223372036854775807,"input_tokens_details":{"cached_tokens":0},"output_tokens":1,"output_tokens_details":{"reasoning_tokens":0}}}`},
		{"openai cached exceeds partial total", ParseOpenAIUsage, `{"id":"bad","usage":{"total_tokens":5,"input_tokens_details":{"cached_tokens":6}}}`},
		{"openai reasoning exceeds partial total", ParseOpenAIUsage, `{"id":"bad","usage":{"total_tokens":5,"output_tokens_details":{"reasoning_tokens":6}}}`},
		{"openai detail lower bound exceeds total", ParseOpenAIUsage, `{"id":"bad","usage":{"total_tokens":5,"input_tokens_details":{"cached_tokens":3},"output_tokens_details":{"reasoning_tokens":3}}}`},
		{"arithmetic overflow", ParseOpenAIUsage, `{"id":"bad","usage":{"input_tokens":9223372036854775807,"output_tokens":1,"total_tokens":9223372036854775807}}`},
		{"integer overflow", ParseOpenAIUsage, `{"usage":{"input_tokens":9223372036854775808}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.parse([]byte(test.payload))
			if err == nil {
				t.Fatalf("invalid usage succeeded: %#v", got)
			}
			if !reflect.DeepEqual(got.TokenUsage, usage.TokenUsage{}) {
				t.Fatalf("invalid usage leaked tokens: %#v", got.TokenUsage)
			}
		})
	}
}

func TestProviderUsageDoesNotGuessMissingBreakdowns(t *testing.T) {
	openAI, err := ParseOpenAIUsage([]byte(`{
		"id":"resp_partial","usage":{"input_tokens":9,"output_tokens":4,"total_tokens":13}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(openAI.TokenUsage, usage.TokenUsage{}) {
		t.Fatalf("missing OpenAI details were guessed: %#v", openAI.TokenUsage)
	}

	anthropic, err := ParseAnthropicUsage([]byte(`{
		"id":"msg_partial","usage":{"input_tokens":9,"cache_creation_input_tokens":0,"output_tokens":4}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := usage.TokenUsage{InputNonCached: usage.Int64(9), InputCacheWriteUnknown: usage.Int64(0)}
	if !reflect.DeepEqual(anthropic.TokenUsage, want) {
		t.Fatalf("missing Anthropic details were guessed: %#v", anthropic.TokenUsage)
	}
}

func TestProviderUsageRejectsUnknownAndMalformedJSON(t *testing.T) {
	for _, payload := range []string{`{"object":"error"}`, `{`, `null`, `[]`} {
		_, err := ParseOpenAIUsage([]byte(payload))
		if err == nil {
			t.Errorf("payload %q succeeded", payload)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("payload %q returned empty error", payload)
		}
	}
}

func TestParseAnthropicPreservesMessageStopReason(t *testing.T) {
	got, err := ParseAnthropicUsage([]byte(`{
		"id":"msg_stop","stop_reason":"end_turn",
		"usage":{"output_tokens":2,"output_tokens_details":{"thinking_tokens":0}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "end_turn" {
		t.Fatalf("status = %q, want end_turn", got.Status)
	}
}

func TestParseOpenAIPreservesKnownPartialComponents(t *testing.T) {
	got, err := ParseOpenAIUsage([]byte(`{
		"id":"resp_partial_components","usage":{
			"input_tokens_details":{"cached_tokens":2,"cache_write_tokens":3},
			"output_tokens_details":{"reasoning_tokens":4}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := usage.TokenUsage{
		InputCacheRead: usage.Int64(2), InputCacheWrite: usage.Int64(3),
		OutputReasoning: usage.Int64(4),
	}
	if !reflect.DeepEqual(got.TokenUsage, want) {
		t.Fatalf("partial components = %#v, want %#v", got.TokenUsage, want)
	}
}

func TestParseOpenAIPreservesTopLevelGenericCacheWrite(t *testing.T) {
	got, err := ParseOpenAIUsage([]byte(`{
		"usage":{"input_tokens":10,"cache_write_tokens":3,
		"input_tokens_details":{"cached_tokens":2}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.TokenUsage.InputCacheWrite == nil || *got.TokenUsage.InputCacheWrite != 3 ||
		got.TokenUsage.InputNonCached == nil || *got.TokenUsage.InputNonCached != 5 {
		t.Fatalf("tokens = %#v", got.TokenUsage)
	}
}

func TestParseAnthropicPreservesPartialTTLBreakdown(t *testing.T) {
	got, err := ParseAnthropicUsage([]byte(`{
		"usage":{"cache_creation_input_tokens":7,
		"cache_creation":{"ephemeral_5m_input_tokens":4}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := usage.TokenUsage{
		InputCacheWrite5m: usage.Int64(4), InputCacheWriteUnknown: usage.Int64(3),
	}
	if !reflect.DeepEqual(got.TokenUsage, want) {
		t.Fatalf("partial TTL = %#v, want %#v", got.TokenUsage, want)
	}
}

func TestParseOpenAILargeInclusiveTotalDoesNotDoubleCountDetails(t *testing.T) {
	got, err := ParseOpenAIUsage([]byte(`{
		"usage":{"input_tokens":9223372036854775807,"total_tokens":9223372036854775807,
		"input_tokens_details":{"cached_tokens":1}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.TokenUsage.InputNonCached == nil || *got.TokenUsage.InputNonCached != 9223372036854775806 ||
		got.TokenUsage.InputCacheRead == nil || *got.TokenUsage.InputCacheRead != 1 {
		t.Fatalf("tokens = %#v", got.TokenUsage)
	}
}

func TestParseAnthropicPreservesKnownReasoningWithoutOutputTotal(t *testing.T) {
	got, err := ParseAnthropicUsage([]byte(`{
		"usage":{"output_tokens_details":{"thinking_tokens":4}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := usage.TokenUsage{OutputReasoning: usage.Int64(4)}
	if !reflect.DeepEqual(got.TokenUsage, want) {
		t.Fatalf("tokens = %#v, want %#v", got.TokenUsage, want)
	}
}
