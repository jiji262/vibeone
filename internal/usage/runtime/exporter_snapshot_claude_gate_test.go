package runtime

import (
	"context"
	"testing"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
)

func TestParseClaudeOriginalExporterAcceptsEnhancedTelemetryAlias(t *testing.T) {
	settings := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1",` +
		`"ENABLE_ENHANCED_TELEMETRY_BETA":"1","OTEL_TRACES_EXPORTER":"otlp"}}`)
	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, settings)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot.Destination(otel.SignalTraces); !ok {
		t.Fatal("enhanced telemetry alias did not enable traces")
	}
}

func TestParseClaudeOriginalExporterRejectsInvalidTelemetryGate(t *testing.T) {
	settings := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"yes","OTEL_LOGS_EXPORTER":"otlp"}}`)
	if _, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, settings); err == nil {
		t.Fatal("invalid Claude telemetry gate accepted")
	}
}

func TestParseClaudeOriginalExporterValidatesSelectorsWhileTelemetryGatedOff(t *testing.T) {
	settings := []string{
		`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0","OTEL_LOGS_EXPORTER":"bogus"}}`,
		`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0","OTEL_METRICS_EXPORTER":"otlp,otlp"}}`,
		`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","CLAUDE_CODE_ENHANCED_TELEMETRY_BETA":"0",` +
			`"OTEL_TRACES_EXPORTER":"bogus"}}`,
	}
	for _, fixture := range settings {
		if _, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, []byte(fixture)); err == nil {
			t.Fatalf("gated invalid Claude selector accepted: %s", fixture)
		}
	}
}
