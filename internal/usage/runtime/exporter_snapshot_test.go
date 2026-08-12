package runtime

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
)

func TestParseClaudeOriginalExporterAppliesSignalPrecedence(t *testing.T) {
	root := t.TempDir()
	ca := writeTLSFixture(t, root, tlsFixture{"ca.pem", "CA"})
	cert := writeTLSFixture(t, root, tlsFixture{"client.pem", "CERT"})
	key := writeTLSFixture(t, root, tlsFixture{"client.key", "KEY"})
	settings := []byte(`{"env":{` +
		`"CLAUDE_CODE_ENABLE_TELEMETRY":"1","CLAUDE_CODE_ENHANCED_TELEMETRY_BETA":"1",` +
		`"OTEL_LOGS_EXPORTER":"otlp","OTEL_TRACES_EXPORTER":"console,otlp","OTEL_METRICS_EXPORTER":"none",` +
		`"OTEL_EXPORTER_OTLP_PROTOCOL":"http/protobuf","OTEL_EXPORTER_OTLP_ENDPOINT":"https://base.example/root",` +
		`"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=Bearer%20base,X-Team=usage",` +
		`"OTEL_EXPORTER_OTLP_COMPRESSION":"gzip",` +
		`"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":"grpc","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"https://logs.example:4317",` +
		`"OTEL_EXPORTER_OTLP_LOGS_HEADERS":"Authorization=Bearer%20logs",` +
		`"OTEL_EXPORTER_OTLP_LOGS_COMPRESSION":"none",` +
		`"OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE":"` + ca + `",` +
		`"OTEL_EXPORTER_OTLP_LOGS_CLIENT_CERTIFICATE":"` + cert + `",` +
		`"OTEL_EXPORTER_OTLP_LOGS_CLIENT_KEY":"` + key + `",` +
		`"NODE_EXTRA_CA_CERTS":"` + ca + `","CLAUDE_CODE_CLIENT_CERT":"` + cert + `",` +
		`"CLAUDE_CODE_CLIENT_KEY":"` + key + `"}}`)

	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, settings)
	if err != nil {
		t.Fatal(err)
	}
	logs, ok := snapshot.Destination(otel.SignalLogs)
	if !ok || logs.Protocol() != "grpc" || logs.Endpoint() != "https://logs.example:4317" || logs.GRPCCompressor() != "" {
		t.Fatalf("logs = %#v, ok=%t", logs, ok)
	}
	if got := logs.Metadata().Get("authorization"); len(got) != 1 || got[0] != "Bearer logs" {
		t.Fatalf("logs metadata = %#v", logs.Metadata())
	}
	if tls := logs.TLS(); string(tls.CABundle) != "CA" || string(tls.ClientCert) != "CERT" || string(tls.ClientKey) != "KEY" {
		t.Fatalf("logs TLS = %#v", tls)
	}
	traces, ok := snapshot.Destination(otel.SignalTraces)
	if !ok || traces.Protocol() != "http" || traces.Endpoint() != "https://base.example/root/v1/traces" {
		t.Fatalf("traces = %#v, ok=%t", traces, ok)
	}
	if traces.Headers().Get("Authorization") != "Bearer base" || traces.ContentType() != "application/x-protobuf" ||
		traces.ContentEncoding() != "gzip" {
		t.Fatalf("traces headers/content type = %#v / %q", traces.Headers(), traces.ContentType())
	}
	if tls := traces.TLS(); string(tls.CABundle) != "CA" || string(tls.ClientCert) != "CERT" || string(tls.ClientKey) != "KEY" {
		t.Fatalf("traces TLS = %#v", tls)
	}
	if _, ok := snapshot.Destination(otel.SignalMetrics); ok {
		t.Fatal("disabled metrics exporter was captured")
	}
}

func TestParseCodexOriginalExporterSupportsTablesAndInlineValues(t *testing.T) {
	root := t.TempDir()
	ca := writeTLSFixture(t, root, tlsFixture{"ca.pem", "CA"})
	config := []byte(`[otel]
exporter = { otlp-http = { endpoint = "https://logs.example/v1/logs", protocol = "binary", headers = { Authorization = "Bearer secret" } } }

[otel.trace_exporter."otlp-grpc"]
endpoint = "https://traces.example:4317"
headers = { "x-api-key" = "trace-secret" }

[otel.trace_exporter."otlp-grpc".tls]
ca-certificate = "` + ca + `"

[otel.metrics_exporter."otlp-http"]
endpoint = "https://metrics.example/v1/metrics"
protocol = "json"
`)
	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Codex, config)
	if err != nil {
		t.Fatal(err)
	}
	logs, _ := snapshot.Destination(otel.SignalLogs)
	traces, _ := snapshot.Destination(otel.SignalTraces)
	metrics, _ := snapshot.Destination(otel.SignalMetrics)
	if logs.Protocol() != "http" || logs.Headers().Get("Authorization") != "Bearer secret" {
		t.Fatalf("logs = %#v / %#v", logs, logs.Headers())
	}
	if traces.Protocol() != "grpc" || traces.Metadata().Get("x-api-key")[0] != "trace-secret" || string(traces.TLS().CABundle) != "CA" {
		t.Fatalf("traces = %#v / %#v", traces, traces.Metadata())
	}
	if metrics.ContentType() != "application/json" {
		t.Fatalf("metrics content type = %q", metrics.ContentType())
	}
}

func TestParseCodexOriginalExporterDoesNotAliasQuotedNULKey(t *testing.T) {
	config := []byte("[\"otel\\u0000exporter\\u0000otlp-grpc\"]\nendpoint = \"https://collector.example\"\n")
	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Codex, config)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot.Destination(otel.SignalLogs); ok {
		t.Fatal("unrelated quoted TOML key aliased to Codex exporter")
	}
}

func TestParseOriginalExporterRejectsMalformedDuplicateUnsupportedAndSecrets(t *testing.T) {
	tests := []struct {
		name   string
		source overlay.Source
		data   string
	}{
		{"malformed Claude", overlay.Claude, `{"env":`},
		{"duplicate Claude", overlay.Claude, `{"env":{"OTEL_LOGS_EXPORTER":"otlp","OTEL_LOGS_EXPORTER":"none"}}`},
		{"duplicate Claude root", overlay.Claude, `{"env":{},"env":{}}`},
		{"secret Claude duplicate key", overlay.Claude, `{"env":{"SUPER_SECRET":"one","SUPER_SECRET":"two"}}`},
		{"unknown Claude", overlay.Claude, `{"env":{"OTEL_EXPORTER_OTLP_PASSWORD":"SUPER_SECRET"}}`},
		{"case variant Claude", overlay.Claude, `{"Env":{"OTEL_LOGS_EXPORTER":"otlp"}}`},
		{"case variant Claude env", overlay.Claude, `{"env":{"otel_logs_exporter":"otlp"}}`},
		{"duplicate Codex", overlay.Codex, "[otel]\nexporter = \"none\"\nexporter = \"none\"\n"},
		{"unsupported Codex", overlay.Codex, "[otel]\nexporter = \"statsig\"\n"},
		{"invalid Codex protocol", overlay.Codex, "[otel]\nexporter = { otlp-http = { endpoint = \"https://collector.example\", protocol = \"yaml\" } }\n"},
		{"unknown Codex field", overlay.Codex, "[otel]\nexporter = { otlp-grpc = { endpoint = \"https://collector.example\", password = \"SUPER_SECRET\" } }\n"},
		{"duplicate Codex header", overlay.Codex, "[otel]\nexporter = { otlp-grpc = { endpoint = \"https://collector.example\", headers = { Authorization = \"one\", authorization = \"two\" } } }\n"},
		{"secret Codex duplicate key", overlay.Codex, "[otel]\nexporter = { otlp-grpc = { endpoint = \"https://collector.example\", headers = { SUPER_SECRET = \"one\", SUPER_SECRET = \"two\" } } }\n"},
		{"dynamic Claude auth", overlay.Claude, `{"otelHeadersHelper":"/secret/helper","env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"http/protobuf","OTEL_EXPORTER_OTLP_ENDPOINT":"https://collector.example"}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseOriginalExporterSnapshot(context.Background(), test.source, []byte(test.data))
			if err == nil {
				t.Fatal("invalid exporter accepted")
			}
			for _, secret := range []string{"/secret/helper", "SUPER_SECRET"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error exposed secret: %v", err)
				}
			}
		})
	}
}

func TestParseClaudeOriginalExporterRejectsInvalidHeaderWithoutValueLeak(t *testing.T) {
	settings := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"http/protobuf",` +
		`"OTEL_EXPORTER_OTLP_ENDPOINT":"https://collector.example",` +
		`"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=SUPER_SECRET%0Ainjected"}}`)
	_, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, settings)
	if err == nil || strings.Contains(err.Error(), "SUPER_SECRET") {
		t.Fatalf("invalid header error = %v", err)
	}
}

func TestParseClaudeOriginalExporterUsesStandardEndpointDefault(t *testing.T) {
	settings := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp"}}`)
	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, settings)
	if err != nil {
		t.Fatal(err)
	}
	logs, ok := snapshot.Destination(otel.SignalLogs)
	if !ok || logs.Protocol() != "http" || logs.ContentType() != "application/x-protobuf" ||
		logs.Endpoint() != "http://localhost:4318/v1/logs" {
		t.Fatalf("default logs destination = %#v, ok=%t", logs, ok)
	}
}

func TestParseClaudeOriginalExporterHonorsTelemetryGates(t *testing.T) {
	disabled := []byte(`{"env":{"OTEL_LOGS_EXPORTER":"otlp","OTEL_TRACES_EXPORTER":"otlp"}}`)
	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, disabled)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot.Destination(otel.SignalLogs); ok {
		t.Fatal("disabled Claude telemetry produced a logs destination")
	}

	traceDisabled := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1",` +
		`"OTEL_LOGS_EXPORTER":"otlp","OTEL_TRACES_EXPORTER":"otlp"}}`)
	snapshot, err = ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, traceDisabled)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot.Destination(otel.SignalLogs); !ok {
		t.Fatal("enabled Claude telemetry omitted logs")
	}
	if _, ok := snapshot.Destination(otel.SignalTraces); ok {
		t.Fatal("Claude traces ignored the enhanced telemetry gate")
	}
}

func TestParseClaudeOriginalExporterFreezesBareGRPCServerName(t *testing.T) {
	settings := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"grpc",` +
		`"OTEL_EXPORTER_OTLP_ENDPOINT":"[2001:db8::1]:4317"}}`)
	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, settings)
	if err != nil {
		t.Fatal(err)
	}
	logs, ok := snapshot.Destination(otel.SignalLogs)
	if !ok || logs.TLS().ServerName != "2001:db8::1" {
		t.Fatalf("bare gRPC destination = %#v / %#v", logs, logs.TLS())
	}
}

func TestParseOriginalExporterReturnsEmptySnapshotWithoutOTLP(t *testing.T) {
	for source, data := range map[overlay.Source][]byte{
		overlay.Claude: []byte(`{"env":{"OTEL_LOGS_EXPORTER":"console"}}`),
		overlay.Codex:  []byte("[otel]\nexporter = \"none\"\n"),
	} {
		snapshot, err := ParseOriginalExporterSnapshot(context.Background(), source, data)
		if err != nil {
			t.Fatal(err)
		}
		for _, signal := range []otel.Signal{otel.SignalLogs, otel.SignalTraces, otel.SignalMetrics} {
			if _, ok := snapshot.Destination(signal); ok {
				t.Fatalf("%s produced %s destination", source, signal)
			}
		}
	}
}

func TestSourceAwareOriginalExporterSnapshotKeepsSourcesIndependent(t *testing.T) {
	claude := parseSnapshotFixture(t, overlay.Claude,
		`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"http/protobuf","OTEL_EXPORTER_OTLP_ENDPOINT":"https://claude.example"}}`)
	codex := parseSnapshotFixture(t, overlay.Codex,
		"[otel]\nexporter = { otlp-http = { endpoint = \"https://codex.example/v1/logs\", protocol = \"binary\" } }\n")
	combined, err := combineOriginalExporterSnapshots(claude, codex)
	if err != nil {
		t.Fatal(err)
	}
	claudeLogs, _ := combined.DestinationFor(overlay.Claude, otel.SignalLogs)
	codexLogs, _ := combined.DestinationFor(overlay.Codex, otel.SignalLogs)
	if claudeLogs.Endpoint() != "https://claude.example/v1/logs" ||
		codexLogs.Endpoint() != "https://codex.example/v1/logs" {
		t.Fatalf("source snapshots merged: Claude=%q Codex=%q", claudeLogs.Endpoint(), codexLogs.Endpoint())
	}
	if _, ok := combined.DestinationFor(overlay.Source("other"), otel.SignalLogs); ok {
		t.Fatal("unknown source resolved")
	}
}

func TestParseOriginalExporterTLSRejectsSymlinkAndOversizeWithoutPathLeak(t *testing.T) {
	root := t.TempDir()
	target := writeTLSFixture(t, root, tlsFixture{"target.pem", "CA"})
	symlink := filepath.Join(root, "secret-link.pem")
	if err := os.Symlink(target, symlink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	data := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"grpc",` +
		`"OTEL_EXPORTER_OTLP_ENDPOINT":"https://collector.example:4317",` +
		`"OTEL_EXPORTER_OTLP_CERTIFICATE":"` + symlink + `"}}`)
	_, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, data)
	if err == nil || strings.Contains(err.Error(), symlink) {
		t.Fatalf("symlink error = %v", err)
	}
}

func TestParseOriginalExporterTLSRejectsOversizeWithoutPathLeak(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "oversize-secret.pem")
	if err := os.WriteFile(path, bytes.Repeat([]byte{'A'}, originalTLSMaterialLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_PROTOCOL":"grpc",` +
		`"OTEL_EXPORTER_OTLP_ENDPOINT":"https://collector.example:4317",` +
		`"OTEL_EXPORTER_OTLP_CERTIFICATE":"` + path + `"}}`)
	_, err := ParseOriginalExporterSnapshot(context.Background(), overlay.Claude, data)
	if err == nil || strings.Contains(err.Error(), path) {
		t.Fatalf("oversize error = %v", err)
	}
}

type tlsFixture struct{ name, value string }

func parseSnapshotFixture(t *testing.T, source overlay.Source, data string) otel.OriginalExporterSnapshot {
	t.Helper()
	snapshot, err := ParseOriginalExporterSnapshot(context.Background(), source, []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func writeTLSFixture(t *testing.T, root string, fixture tlsFixture) string {
	t.Helper()
	path := filepath.Join(root, fixture.name)
	if err := os.WriteFile(path, []byte(fixture.value), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
