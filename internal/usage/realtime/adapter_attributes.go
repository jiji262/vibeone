package realtime

import (
	"strconv"
	"unicode"
	"unicode/utf8"

	"cursor/internal/usage"
)

const providerUsageKind = "provider_usage"

const httpStatusAttribute = "http.status_code"

var providerTextAttributes = []struct {
	key   string
	apply func(*providerEvidence, string)
}{
	{key: "provider", apply: func(value *providerEvidence, item string) { value.provider = item }},
	{key: "model", apply: func(value *providerEvidence, item string) { value.model = item }},
	{key: "status", apply: func(value *providerEvidence, item string) { value.status = item }},
	{key: "billing_surface", apply: func(value *providerEvidence, item string) { value.billingSurface = item }},
	{key: "region", apply: func(value *providerEvidence, item string) { value.region = item }},
	{key: "tier", apply: func(value *providerEvidence, item string) { value.tier = item }},
}

var providerTokenAttributes = []struct {
	key   string
	apply func(*usage.TokenUsage, *int64)
}{
	{key: "input_non_cached", apply: func(value *usage.TokenUsage, item *int64) { value.InputNonCached = item }},
	{key: "input_cache_read", apply: func(value *usage.TokenUsage, item *int64) { value.InputCacheRead = item }},
	{key: "input_cache_write", apply: func(value *usage.TokenUsage, item *int64) { value.InputCacheWrite = item }},
	{key: "input_cache_write_5m", apply: func(value *usage.TokenUsage, item *int64) { value.InputCacheWrite5m = item }},
	{key: "input_cache_write_1h", apply: func(value *usage.TokenUsage, item *int64) { value.InputCacheWrite1h = item }},
	{key: "input_cache_write_unknown", apply: func(value *usage.TokenUsage, item *int64) { value.InputCacheWriteUnknown = item }},
	{key: "output_non_reasoning", apply: func(value *usage.TokenUsage, item *int64) { value.OutputNonReasoning = item }},
	{key: "output_reasoning", apply: func(value *usage.TokenUsage, item *int64) { value.OutputReasoning = item }},
}

var providerAttributeKeys = func() map[string]struct{} {
	keys := make(map[string]struct{}, len(providerTextAttributes)+len(providerTokenAttributes))
	for _, field := range providerTextAttributes {
		keys[field.key] = struct{}{}
	}
	for _, field := range providerTokenAttributes {
		keys[field.key] = struct{}{}
	}
	return keys
}()

type providerEvidence struct {
	present                      bool
	provider, model, status      string
	billingSurface, region, tier string
	tokens                       usage.TokenUsage
}

type wireEvidence struct{ httpStatus *int64 }

func parseProviderEvidence(record SemanticRecord) (providerEvidence, error) {
	if record.Kind != providerUsageKind {
		return providerEvidence{}, nil
	}
	for key := range record.Attributes {
		if _, allowed := providerAttributeKeys[key]; !allowed {
			return providerEvidence{}, invalidProviderAttributes()
		}
	}
	result := providerEvidence{present: true}
	for _, field := range providerTextAttributes {
		value, exists := record.Attributes[field.key]
		if !exists {
			continue
		}
		if !validProviderText(value) {
			return providerEvidence{}, invalidProviderAttributes()
		}
		field.apply(&result, value)
	}
	for _, field := range providerTokenAttributes {
		value, exists := record.Attributes[field.key]
		if !exists {
			continue
		}
		parsed, err := parseProviderToken(value)
		if err != nil {
			return providerEvidence{}, invalidProviderAttributes()
		}
		field.apply(&result.tokens, parsed)
	}
	if err := usage.ValidateTokenUsage(result.tokens); err != nil {
		return providerEvidence{}, invalidProviderAttributes()
	}
	return result, nil
}

func parseWireEvidence(record SemanticRecord) (wireEvidence, error) {
	value, exists := record.Attributes[httpStatusAttribute]
	if !exists {
		return wireEvidence{}, nil
	}
	parsed, err := parseProviderToken(value)
	if err != nil || *parsed < 100 || *parsed > 999 {
		return wireEvidence{}, &factMappingError{reason: "invalid HTTP status attribute"}
	}
	return wireEvidence{httpStatus: parsed}, nil
}

func validProviderText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func parseProviderToken(value string) (*int64, error) {
	if value == "" {
		return nil, invalidProviderAttributes()
	}
	for index := range len(value) {
		if value[index] < '0' || value[index] > '9' {
			return nil, invalidProviderAttributes()
		}
	}
	parsed, err := strconv.ParseUint(value, 10, 63)
	if err != nil {
		return nil, invalidProviderAttributes()
	}
	result := int64(parsed)
	return &result, nil
}

func invalidProviderAttributes() error {
	return &factMappingError{reason: "invalid provider usage attributes"}
}

type factMappingError struct{ reason string }

func (err *factMappingError) Error() string {
	return "realtime fact mapping validation failed: " + err.reason
}

// 只跳过已知的诊断通道；Relay 独有的 provider_usage 和混合批次仍参与计价。
func telemetryOnly(envelope CaptureEnvelope) bool {
	if envelope.Source == usage.SourceClaude && envelope.Kind == "claude_raw_api_body" && len(envelope.Records) == 0 {
		return true
	}
	if envelope.Source != otelFactSource {
		return false
	}
	for _, record := range envelopeSemanticRecords(envelope) {
		switch record.Kind {
		case "otel_metric", "otel_span", "otel_log":
		default:
			return false
		}
	}
	return true
}
