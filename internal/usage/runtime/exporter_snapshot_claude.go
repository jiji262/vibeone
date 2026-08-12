package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

type claudeExporterParser struct {
	ctx      context.Context
	document map[string]json.RawMessage
	env      map[string]string
}

func parseClaudeOriginalExporter(ctx context.Context, data []byte) (otel.OriginalExporterSnapshot, error) {
	document, env, err := decodeClaudeExporterEnv(data)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	selected := make(map[otel.Signal]bool, len(originalExporterSignals))
	for _, signal := range originalExporterSignals {
		selected[signal.value], err = claudeOTLPEnabled(env, signal)
		if err != nil {
			return otel.OriginalExporterSnapshot{}, err
		}
	}
	enabled, enhanced, err := claudeTelemetryEnabled(env)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	if !enabled {
		return emptyOriginalExporterSnapshot()
	}
	parser := claudeExporterParser{ctx: ctx, document: document, env: env}
	configs := make(map[otel.Signal]otel.DestinationConfig)
	for _, signal := range originalExporterSignals {
		if signal.value == otel.SignalTraces && !enhanced {
			continue
		}
		if !selected[signal.value] {
			continue
		}
		config, err := parser.destination(signal)
		if err != nil {
			return otel.OriginalExporterSnapshot{}, err
		}
		configs[signal.value] = config
	}
	return buildOriginalExporterSnapshot(configs)
}

func decodeClaudeExporterEnv(data []byte) (map[string]json.RawMessage, map[string]string, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]json.RawMessage{}, map[string]string{}, nil
	}
	if err := validateClaudeJSON(data); err != nil {
		return nil, nil, err
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil || document == nil {
		return nil, nil, errors.New("decode Claude original exporter settings")
	}
	var rawEnv map[string]json.RawMessage
	if raw, exists := document["env"]; exists {
		if err := json.Unmarshal(raw, &rawEnv); err != nil || rawEnv == nil {
			return nil, nil, errors.New("decode Claude original exporter environment")
		}
	}
	if err := validateClaudeExporterKeys(document, rawEnv); err != nil {
		return nil, nil, err
	}
	env := make(map[string]string, len(rawEnv))
	for key, raw := range rawEnv {
		if !claudeExporterEnvKey(key) {
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, nil, fmt.Errorf("Claude original exporter variable %s must be a string", key)
		}
		env[key] = strings.TrimSpace(value)
	}
	return document, env, nil
}

func claudeExporterEnvKey(key string) bool {
	_, known := claudeTransportKeys[key]
	return strings.HasPrefix(key, "OTEL_") || known
}

func claudeOTLPEnabled(env map[string]string, signal originalExporterSignal) (bool, error) {
	raw := env["OTEL_"+signal.env+"_EXPORTER"]
	if raw == "" {
		return false, nil
	}
	allowed := map[string]bool{"none": true, "console": true, "otlp": true}
	if signal.value == otel.SignalMetrics {
		allowed["prometheus"] = true
	}
	seen, enabled := map[string]bool{}, false
	for _, value := range strings.Split(raw, ",") {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" || !allowed[value] || seen[value] {
			return false, fmt.Errorf("Claude %s exporter selection is unsupported", signal.path)
		}
		seen[value], enabled = true, enabled || value == "otlp"
	}
	return enabled, nil
}

func (parser claudeExporterParser) destination(signal originalExporterSignal) (otel.DestinationConfig, error) {
	protocol := claudeSignalValue(parser.env, signal, "PROTOCOL")
	if protocol == "" {
		protocol = "http/protobuf"
	}
	normalized, contentType, err := normalizeClaudeProtocol(protocol)
	if err != nil {
		return otel.DestinationConfig{}, err
	}
	endpoint, err := claudeEndpoint(parser.env, signal, normalized)
	if err != nil {
		return otel.DestinationConfig{}, err
	}
	headers, err := parseClaudeHeaders(claudeSignalValue(parser.env, signal, "HEADERS"))
	if err != nil {
		return otel.DestinationConfig{}, err
	}
	if normalized == "http" && claudeHasHeadersHelper(parser.document) {
		return otel.DestinationConfig{}, errors.New("Claude dynamic original exporter headers are unsupported")
	}
	tls, err := parser.tls(signal, normalized, endpoint)
	if err != nil {
		return otel.DestinationConfig{}, err
	}
	config, err := newOriginalDestinationConfig(originalDestinationInput{
		protocol: normalized, endpoint: endpoint, contentType: contentType, headers: headers, tls: tls,
	})
	if err != nil {
		return otel.DestinationConfig{}, err
	}
	return parser.applyCompression(config, signal, normalized)
}

func normalizeClaudeProtocol(value string) (string, string, error) {
	switch strings.ToLower(value) {
	case "grpc":
		return "grpc", "", nil
	case "http/protobuf":
		return "http", "application/x-protobuf", nil
	case "http/json":
		return "http", "application/json", nil
	default:
		return "", "", errors.New("Claude original exporter protocol is unsupported")
	}
}

func claudeSignalValue(env map[string]string, signal originalExporterSignal, field string) string {
	if value := env["OTEL_EXPORTER_OTLP_"+signal.env+"_"+field]; value != "" {
		return value
	}
	return env["OTEL_EXPORTER_OTLP_"+field]
}

func claudeEndpoint(env map[string]string, signal originalExporterSignal, protocol string) (string, error) {
	if specific := env["OTEL_EXPORTER_OTLP_"+signal.env+"_ENDPOINT"]; specific != "" {
		return specific, nil
	}
	generic := env["OTEL_EXPORTER_OTLP_ENDPOINT"]
	if generic == "" {
		if protocol == "http" {
			return "http://localhost:4318/v1/" + signal.path, nil
		}
		return "http://localhost:4317", nil
	}
	if protocol != "http" {
		return generic, nil
	}
	parsed, err := url.Parse(generic)
	if err != nil || parsed.Host == "" {
		return "", errors.New("Claude original exporter endpoint is invalid")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/v1/" + signal.path
	return parsed.String(), nil
}

func claudeHasHeadersHelper(document map[string]json.RawMessage) bool {
	raw, exists := document["otelHeadersHelper"]
	if !exists {
		return false
	}
	var value string
	return json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) != ""
}

func parseClaudeHeaders(raw string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	result := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		key, value, exists := strings.Cut(pair, "=")
		if !exists {
			return nil, errors.New("Claude original exporter headers are malformed")
		}
		key, keyErr := url.PathUnescape(strings.TrimSpace(key))
		value, valueErr := url.PathUnescape(strings.TrimSpace(value))
		if keyErr != nil || valueErr != nil || key == "" {
			return nil, errors.New("Claude original exporter headers are malformed")
		}
		for existing := range result {
			if strings.EqualFold(existing, key) {
				return nil, errors.New("Claude original exporter headers contain duplicates")
			}
		}
		result[key] = value
	}
	return result, nil
}

func (parser claudeExporterParser) applyCompression(config otel.DestinationConfig,
	signal originalExporterSignal, protocol string) (otel.DestinationConfig, error) {
	compression := strings.ToLower(claudeSignalValue(parser.env, signal, "COMPRESSION"))
	if compression == "" || compression == "none" {
		return config, nil
	}
	if compression != "gzip" {
		return otel.DestinationConfig{}, errors.New("Claude original exporter compression is unsupported")
	}
	if protocol == "grpc" {
		config.GRPCCompressor = "gzip"
	} else {
		config.ContentEncoding = "gzip"
	}
	return config, nil
}

func (parser claudeExporterParser) tls(signal originalExporterSignal, protocol, endpoint string) (realtime.TLSSnapshot, error) {
	files := originalTLSFiles{}
	if protocol == "grpc" {
		files.ca = claudeSignalValue(parser.env, signal, "CERTIFICATE")
		files.cert = claudeSignalValue(parser.env, signal, "CLIENT_CERTIFICATE")
		files.key = claudeSignalValue(parser.env, signal, "CLIENT_KEY")
	} else {
		files.ca = parser.env["NODE_EXTRA_CA_CERTS"]
		files.cert = parser.env["CLAUDE_CODE_CLIENT_CERT"]
		files.key = parser.env["CLAUDE_CODE_CLIENT_KEY"]
		if parser.env["CLAUDE_CODE_CLIENT_KEY_PASSPHRASE"] != "" {
			return realtime.TLSSnapshot{}, errors.New("Claude encrypted original exporter client keys are unsupported")
		}
	}
	if protocol == "grpc" {
		insecure, err := claudeGRPCInsecure(parser.env, signal, endpoint)
		if err != nil {
			return realtime.TLSSnapshot{}, err
		}
		if insecure {
			return realtime.TLSSnapshot{}, nil
		}
	}
	snapshot, err := loadOriginalTLS(parser.ctx, files)
	if err != nil || protocol != "grpc" {
		return snapshot, err
	}
	if !strings.Contains(endpoint, "://") && snapshot.ServerName == "" {
		parsed, parseErr := url.Parse("//" + endpoint)
		if parseErr != nil || parsed.Hostname() == "" {
			return realtime.TLSSnapshot{}, errors.New("Claude original exporter endpoint is invalid")
		}
		snapshot.ServerName = parsed.Hostname()
	}
	return snapshot, nil
}

func claudeGRPCInsecure(env map[string]string, signal originalExporterSignal, endpoint string) (bool, error) {
	lower := strings.ToLower(endpoint)
	if strings.HasPrefix(lower, "http://") {
		return true, nil
	}
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "grpcs://") {
		return false, nil
	}
	value := strings.ToLower(claudeSignalValue(env, signal, "INSECURE"))
	if value == "" || value == "false" {
		return false, nil
	}
	if value == "true" {
		return true, nil
	}
	return false, errors.New("Claude original exporter insecure value is invalid")
}
