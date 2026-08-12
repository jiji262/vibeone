package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var claudeTransportKeys = buildClaudeTransportKeys()

var claudeIgnoredExporterKeys = map[string]struct{}{
	"OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE": {},
}

func buildClaudeTransportKeys() map[string]struct{} {
	result := map[string]struct{}{
		"OTEL_LOGS_EXPORTER": {}, "OTEL_TRACES_EXPORTER": {}, "OTEL_METRICS_EXPORTER": {},
		"CLAUDE_CODE_ENABLE_TELEMETRY": {}, "CLAUDE_CODE_ENHANCED_TELEMETRY_BETA": {},
		"ENABLE_ENHANCED_TELEMETRY_BETA": {},
		"NODE_EXTRA_CA_CERTS":            {}, "CLAUDE_CODE_CLIENT_CERT": {}, "CLAUDE_CODE_CLIENT_KEY": {},
		"CLAUDE_CODE_CLIENT_KEY_PASSPHRASE": {},
	}
	fields := []string{"PROTOCOL", "ENDPOINT", "HEADERS", "CERTIFICATE", "CLIENT_CERTIFICATE", "CLIENT_KEY", "COMPRESSION", "INSECURE"}
	for _, field := range fields {
		result["OTEL_EXPORTER_OTLP_"+field] = struct{}{}
		for _, signal := range originalExporterSignals {
			result["OTEL_EXPORTER_OTLP_"+signal.env+"_"+field] = struct{}{}
		}
	}
	return result
}

func validateClaudeExporterKeys(document, env map[string]json.RawMessage) error {
	if err := rejectClaudeKeyVariant(document, []string{"env", "otelHeadersHelper"}, "settings"); err != nil {
		return err
	}
	known := make(map[string]string, len(claudeTransportKeys)+len(claudeIgnoredExporterKeys))
	for key := range claudeTransportKeys {
		known[strings.ToLower(key)] = key
	}
	for key := range claudeIgnoredExporterKeys {
		known[strings.ToLower(key)] = key
	}
	for key := range env {
		if canonical, exists := known[strings.ToLower(key)]; exists && key != canonical {
			return fmt.Errorf("Claude exporter key %q has unsupported case", key)
		}
		if strings.HasPrefix(strings.ToUpper(key), "OTEL_EXPORTER_OTLP_") {
			if _, supported := claudeTransportKeys[key]; supported {
				continue
			}
			if _, ignored := claudeIgnoredExporterKeys[key]; !ignored {
				return errors.New("Claude original exporter variable is unsupported")
			}
		}
	}
	return nil
}

func rejectClaudeKeyVariant(document map[string]json.RawMessage, keys []string, scope string) error {
	for actual := range document {
		for _, canonical := range keys {
			if strings.EqualFold(actual, canonical) && actual != canonical {
				return fmt.Errorf("Claude %s key %q has unsupported case", scope, actual)
			}
		}
	}
	return nil
}
