package overlay

import "fmt"

// DecodeCodexOriginalExporters validates the complete TOML document and
// materializes only Codex's three supported exporter fields.
func DecodeCodexOriginalExporters(data []byte) (CodexOriginalExporters, error) {
	if len(data) > OriginalExporterConfigLimit {
		return CodexOriginalExporters{}, fmt.Errorf("Codex exporter config exceeds size limit")
	}
	tree, err := decodeCodexOTelTree(data)
	if err != nil {
		return CodexOriginalExporters{}, err
	}
	logs, err := decodeCodexExporter(tree["exporter"], "logs")
	if err != nil {
		return CodexOriginalExporters{}, err
	}
	traces, err := decodeCodexExporter(tree["trace_exporter"], "traces")
	if err != nil {
		return CodexOriginalExporters{}, err
	}
	metrics, err := decodeCodexExporter(tree["metrics_exporter"], "metrics")
	if err != nil {
		return CodexOriginalExporters{}, err
	}
	return CodexOriginalExporters{Logs: logs, Traces: traces, Metrics: metrics}, nil
}

func decodeCodexExporter(value any, signal string) (*CodexExporterConfig, error) {
	if value == nil || value == "none" {
		return nil, nil
	}
	container, ok := value.(map[string]any)
	if !ok || len(container) != 1 {
		return nil, fmt.Errorf("Codex %s exporter is unsupported", signal)
	}
	for protocol, raw := range container {
		fields, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Codex %s exporter transport must be a table", signal)
		}
		return decodeCodexTransport(protocol, fields, signal)
	}
	return nil, fmt.Errorf("Codex %s exporter is empty", signal)
}

func decodeCodexTransport(protocol string, fields map[string]any, signal string) (*CodexExporterConfig, error) {
	allowed := map[string]struct{}{"endpoint": {}, "headers": {}, "tls": {}}
	config := &CodexExporterConfig{}
	switch protocol {
	case "otlp-http":
		allowed["protocol"] = struct{}{}
		wire, err := requiredCodexString(fields, "protocol", signal)
		if err != nil {
			return nil, err
		}
		switch wire {
		case "binary":
			config.Protocol, config.ContentType = "http", "application/x-protobuf"
		case "json":
			config.Protocol, config.ContentType = "http", "application/json"
		default:
			return nil, fmt.Errorf("Codex %s HTTP protocol is unsupported", signal)
		}
	case "otlp-grpc":
		config.Protocol = "grpc"
	default:
		return nil, fmt.Errorf("Codex %s exporter transport is unsupported", signal)
	}
	if err := rejectUnknownCodexFields(fields, allowed, signal); err != nil {
		return nil, err
	}
	endpoint, err := requiredCodexString(fields, "endpoint", signal)
	if err != nil {
		return nil, err
	}
	config.Endpoint = endpoint
	config.Headers, err = decodeCodexStringMap(fields["headers"], signal)
	if err != nil {
		return nil, err
	}
	config.TLS, err = decodeCodexTLS(fields["tls"], signal)
	return config, err
}

func requiredCodexString(fields map[string]any, key, signal string) (string, error) {
	value, ok := fields[key].(string)
	if !ok || value == "" {
		return "", fmt.Errorf("Codex %s exporter requires %s", signal, key)
	}
	return value, nil
}

func rejectUnknownCodexFields(fields map[string]any, allowed map[string]struct{}, signal string) error {
	for key := range fields {
		if _, ok := allowed[key]; !ok {
			return fmt.Errorf("Codex %s exporter field %q is unsupported", signal, key)
		}
	}
	return nil
}

func decodeCodexStringMap(value any, signal string) (map[string]string, error) {
	if value == nil {
		return nil, nil
	}
	table, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("Codex %s exporter headers must be a table", signal)
	}
	result := make(map[string]string, len(table))
	for key, raw := range table {
		text, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("Codex %s exporter header values must be strings", signal)
		}
		result[key] = text
	}
	return result, nil
}

func decodeCodexTLS(value any, signal string) (CodexExporterTLS, error) {
	if value == nil {
		return CodexExporterTLS{}, nil
	}
	table, ok := value.(map[string]any)
	if !ok {
		return CodexExporterTLS{}, fmt.Errorf("Codex %s exporter TLS must be a table", signal)
	}
	allowed := map[string]struct{}{"ca-certificate": {}, "client-certificate": {}, "client-private-key": {}}
	if err := rejectUnknownCodexFields(table, allowed, signal+" TLS"); err != nil {
		return CodexExporterTLS{}, err
	}
	ca, err := optionalCodexString(table, "ca-certificate", signal)
	if err != nil {
		return CodexExporterTLS{}, err
	}
	cert, err := optionalCodexString(table, "client-certificate", signal)
	if err != nil {
		return CodexExporterTLS{}, err
	}
	key, err := optionalCodexString(table, "client-private-key", signal)
	return CodexExporterTLS{CAFile: ca, ClientCertFile: cert, ClientKeyFile: key}, err
}

func optionalCodexString(fields map[string]any, key, signal string) (string, error) {
	value, exists := fields[key]
	if !exists {
		return "", nil
	}
	text, ok := value.(string)
	if !ok || text == "" {
		return "", fmt.Errorf("Codex %s exporter %s must be a path", signal, key)
	}
	return text, nil
}
