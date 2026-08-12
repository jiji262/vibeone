package overlay

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestCodexOverlayRoutesEverySignalAndRestoresOriginal(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`# original signal exporters
[otel]
environment = "prod"
exporter = { otlp-http = { endpoint = "https://logs.example/v1/logs", protocol = "json" } }
log_user_prompt = false

[otel.trace_exporter."otlp-grpc"]
endpoint = "https://traces.example:4317"

[otel.trace_exporter."otlp-grpc".tls]
ca-certificate = "/tmp/original-ca.pem"

[otel.metrics_exporter."otlp-http"]
endpoint = "https://metrics.example/v1/metrics"
protocol = "json"
`)
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	assertCodexLocalSignalExporters(t, paths.CodexConfig)
	assertCodexDecoderSeesLocalSignals(t, paths.CodexConfig)
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.CodexConfig, original)
}

func TestCodexOverlayRestoresDisabledAndUnsupportedSignals(t *testing.T) {
	fixtures := map[string]string{
		"disabled":    "[otel]\nexporter = \"none\"\ntrace_exporter = \"none\"\n",
		"unsupported": "[otel]\nexporter = \"statsig\"\nmetrics_exporter = \"statsig\"\n",
	}
	for name, fixture := range fixtures {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			original := []byte(fixture)
			writeTestFile(t, paths.CodexConfig, original)
			mustEnable(t, manager, Codex)
			assertCodexLocalSignalExporters(t, paths.CodexConfig)
			if err := manager.Disable(Codex); err != nil {
				t.Fatal(err)
			}
			assertFileBytes(t, paths.CodexConfig, original)
		})
	}
}

func TestCodexSignalExporterDriftBlocksComposeAndSurvivesDisable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	applied := "trace_exporter = " + codexLocalExporter(manager.options, "/v1/traces")
	edited := strings.Replace(string(current), applied, `trace_exporter = "none"`, 1)
	writeTestFile(t, paths.CodexConfig, []byte(edited))
	err := manager.Compose(Codex, appendBytes("\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n"))
	var drift *DriftError
	if !errors.As(err, &drift) {
		t.Fatalf("compose error = %v", err)
	}
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(paths.CodexConfig)
	if !strings.Contains(string(data), `trace_exporter = "none"`) || strings.Contains(string(data), testToken) {
		t.Fatalf("drifted trace exporter was not preserved:\n%s", data)
	}
	assertConflictState(t, paths.CodexManifest, "otel.trace_exporter")
}

func TestClaudeOverlayOverridesSignalHeaderPrecedenceAndRestores(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("{\n  \"env\": {\n" +
		"    \"OTEL_EXPORTER_OTLP_HEADERS\": \"Authorization=generic\",\n" +
		"    \"OTEL_EXPORTER_OTLP_LOGS_HEADERS\": \"Authorization=logs\",\n" +
		"    \"OTEL_EXPORTER_OTLP_TRACES_HEADERS\": \"Authorization=traces\",\n" +
		"    \"OTEL_EXPORTER_OTLP_METRICS_HEADERS\": \"Authorization=metrics\"\n" +
		"  }\n}\n")
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)
	assertClaudeLocalSignalHeaders(t, paths.ClaudeSettings)
	if err := manager.Disable(Claude); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
}

func TestClaudeSignalHeaderDriftBlocksComposeAndSurvivesDisable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"OTEL_EXPORTER_OTLP_TRACES_HEADERS":"original"}}`))
	mustEnable(t, manager, Claude)
	current, _ := os.ReadFile(paths.ClaudeSettings)
	edited, err := setClaudeEnv("OTEL_EXPORTER_OTLP_TRACES_HEADERS", "external-edit")(current)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, paths.ClaudeSettings, edited)
	err = manager.Compose(Claude, setClaudeEnv("ANTHROPIC_BASE_URL", "http://relay"))
	var drift *DriftError
	if !errors.As(err, &drift) {
		t.Fatalf("compose error = %v", err)
	}
	if err := manager.Disable(Claude); err != nil {
		t.Fatal(err)
	}
	assertClaudeEnv(t, paths.ClaudeSettings, "OTEL_EXPORTER_OTLP_TRACES_HEADERS", "external-edit")
	assertConflictState(t, paths.ClaudeManifest, "OTEL_EXPORTER_OTLP_TRACES_HEADERS")
}

func assertCodexLocalSignalExporters(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for key, endpoint := range map[string]string{
		"exporter":         defaultEndpoint + "/v1/logs",
		"trace_exporter":   defaultEndpoint + "/v1/traces",
		"metrics_exporter": defaultEndpoint + "/v1/metrics",
	} {
		want := key + ` = { otlp-http = { endpoint = "` + endpoint + `"`
		if !strings.Contains(text, want) {
			t.Fatalf("missing local %s exporter in:\n%s", key, text)
		}
	}
	if strings.Count(text, `"X-CursorHub-Usage-Token" = "`+testToken+`"`) != 3 {
		t.Fatalf("each Codex signal must authenticate locally:\n%s", text)
	}
}

func assertClaudeLocalSignalHeaders(t *testing.T, path string) {
	t.Helper()
	want := "X-CursorHub-Usage-Token=" + testClaudeToken
	for _, key := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_LOGS_HEADERS",
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS", "OTEL_EXPORTER_OTLP_METRICS_HEADERS"} {
		assertClaudeEnv(t, path, key, want)
	}
}

func assertCodexDecoderSeesLocalSignals(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	exporters, err := DecodeCodexOriginalExporters(data)
	if err != nil {
		t.Fatalf("decode applied Codex exporters: %v", err)
	}
	for signal, exporter := range map[string]*CodexExporterConfig{
		"logs": exporters.Logs, "traces": exporters.Traces, "metrics": exporters.Metrics,
	} {
		if exporter == nil || exporter.Protocol != "http" || exporter.ContentType != "application/x-protobuf" {
			t.Fatalf("decoded %s exporter = %#v", signal, exporter)
		}
		if exporter.Headers["X-CursorHub-Usage-Token"] != testToken {
			t.Fatalf("decoded %s token header = %#v", signal, exporter.Headers)
		}
	}
}
