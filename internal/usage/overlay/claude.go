package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
)

var claudeOwnedKeys = []string{
	"CLAUDE_CODE_ENABLE_TELEMETRY",
	"CLAUDE_CODE_ENHANCED_TELEMETRY_BETA",
	"OTEL_METRICS_EXPORTER",
	"OTEL_LOGS_EXPORTER",
	"OTEL_TRACES_EXPORTER",
	"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL",
	"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL",
	"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL",
	"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
	"OTEL_EXPORTER_OTLP_HEADERS",
	"OTEL_EXPORTER_OTLP_METRICS_HEADERS",
	"OTEL_EXPORTER_OTLP_LOGS_HEADERS",
	"OTEL_EXPORTER_OTLP_TRACES_HEADERS",
	"OTEL_LOG_USER_PROMPTS",
	"OTEL_LOG_TOOL_DETAILS",
	"OTEL_LOG_TOOL_CONTENT",
	"OTEL_LOG_RAW_API_BODIES",
}

type claudeOwnedValue struct {
	Present bool            `json:"present"`
	Value   json.RawMessage `json:"value,omitempty"`
}

type claudeOwnership struct {
	EnvPresent bool                        `json:"env_present"`
	Values     map[string]claudeOwnedValue `json:"values"`
}

func applyClaude(data []byte, options Options) ([]byte, json.RawMessage, error) {
	document, env, err := decodeClaude(data)
	if err != nil {
		return nil, nil, err
	}
	owned := captureClaudeOwnership(document, env)
	for key, value := range claudeOverlayValues(options) {
		encoded, _ := json.Marshal(value)
		env[key] = encoded
	}
	if err := setClaudeDocumentEnv(document, env); err != nil {
		return nil, nil, err
	}
	encodedOwned, err := json.Marshal(owned)
	if err != nil {
		return nil, nil, err
	}
	encoded, err := encodeClaude(document)
	return encoded, encodedOwned, err
}

func restoreClaude(data []byte, raw json.RawMessage, options Options) ([]byte, []string, error) {
	document, env, err := decodeClaude(data)
	if err != nil {
		return nil, nil, err
	}
	var owned claudeOwnership
	if err := json.Unmarshal(raw, &owned); err != nil || owned.Values == nil {
		return nil, nil, fmt.Errorf("decode Claude owned values: %w", err)
	}
	conflicts := make([]string, 0)
	applied := claudeOverlayValues(options)
	for _, key := range claudeOwnedKeys {
		if !claudeValueMatches(env[key], applied[key]) {
			conflicts = append(conflicts, key)
			continue
		}
		value := owned.Values[key]
		if value.Present {
			env[key] = bytes.Clone(value.Value)
		} else {
			delete(env, key)
		}
	}
	if len(env) == 0 && !owned.EnvPresent {
		delete(document, "env")
	} else if err := setClaudeDocumentEnv(document, env); err != nil {
		return nil, nil, err
	}
	encoded, err := encodeClaude(document)
	return encoded, conflicts, err
}

func claudeValueMatches(current json.RawMessage, expected string) bool {
	if current == nil {
		return false
	}
	encoded, _ := json.Marshal(expected)
	return bytes.Equal(bytes.TrimSpace(current), encoded)
}

func decodeClaude(data []byte) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]json.RawMessage{}, map[string]json.RawMessage{}, nil
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, nil, fmt.Errorf("Claude settings must be a JSON object: %w", err)
	}
	if document == nil {
		return nil, nil, fmt.Errorf("Claude settings must be a JSON object")
	}
	env := map[string]json.RawMessage{}
	if raw, exists := document["env"]; exists {
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, nil, fmt.Errorf("Claude settings env must be an object: %w", err)
		}
		if env == nil {
			return nil, nil, fmt.Errorf("Claude settings env must be an object")
		}
	}
	return document, env, nil
}

func captureClaudeOwnership(document, env map[string]json.RawMessage) claudeOwnership {
	_, envPresent := document["env"]
	owned := claudeOwnership{EnvPresent: envPresent, Values: map[string]claudeOwnedValue{}}
	for _, key := range claudeOwnedKeys {
		value, present := env[key]
		owned.Values[key] = claudeOwnedValue{Present: present, Value: bytes.Clone(value)}
	}
	return owned
}

func claudeOverlayValues(options Options) map[string]string {
	base := options.Endpoint
	header := "X-CursorHub-Usage-Token=" + options.sourceToken(Claude)
	return map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY":        "1",
		"CLAUDE_CODE_ENHANCED_TELEMETRY_BETA": "1",
		"OTEL_METRICS_EXPORTER":               "otlp",
		"OTEL_LOGS_EXPORTER":                  "otlp",
		"OTEL_TRACES_EXPORTER":                "otlp",
		"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL": "http/protobuf",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":    "http/protobuf",
		"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL":  "http/protobuf",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": base + "/v1/metrics",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":    base + "/v1/logs",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT":  base + "/v1/traces",
		"OTEL_EXPORTER_OTLP_HEADERS":          header,
		"OTEL_EXPORTER_OTLP_METRICS_HEADERS":  header,
		"OTEL_EXPORTER_OTLP_LOGS_HEADERS":     header,
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS":   header,
		"OTEL_LOG_USER_PROMPTS":               "1",
		"OTEL_LOG_TOOL_DETAILS":               "1",
		"OTEL_LOG_TOOL_CONTENT":               "1",
		"OTEL_LOG_RAW_API_BODIES":             "file:" + options.RawBodyRoot,
	}
}

func setClaudeDocumentEnv(document, env map[string]json.RawMessage) error {
	encoded, err := json.Marshal(env)
	if err != nil {
		return err
	}
	document["env"] = encoded
	return nil
}

func encodeClaude(document map[string]json.RawMessage) ([]byte, error) {
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode Claude settings: %w", err)
	}
	return append(data, '\n'), nil
}
