package otel

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
)

const (
	claudeSourceToken = "claude-source-token"
	codexSourceToken  = "codex-source-token"
)

func TestSourceAwareSnapshotKeepsSameSignalDestinationsIndependent(t *testing.T) {
	claude := sourceSnapshot(t, "https://claude.example/v1/logs")
	codex := sourceSnapshot(t, "https://codex.example/v1/logs")
	combined, err := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: claude,
		overlay.Codex:  codex,
	})
	if err != nil {
		t.Fatal(err)
	}
	claudeLogs, claudeOK := combined.DestinationFor(overlay.Claude, SignalLogs)
	codexLogs, codexOK := combined.DestinationFor(overlay.Codex, SignalLogs)
	if !claudeOK || !codexOK || claudeLogs.Endpoint() != "https://claude.example/v1/logs" || codexLogs.Endpoint() != "https://codex.example/v1/logs" {
		t.Fatalf("source destinations = claude:%#v/%t codex:%#v/%t", claudeLogs, claudeOK, codexLogs, codexOK)
	}
	if _, ambiguous := combined.Destination(SignalLogs); ambiguous {
		t.Fatal("source-aware snapshot exposed ambiguous unscoped destination")
	}
}

func TestExporterSourceRecognizesOnlyOfficialCodexOrigins(t *testing.T) {
	for _, service := range []string{
		"codex", "openai-codex", "openai.codex", "codex_cli_rs",
		"codex_exec", "codex_vscode", "codex-app-server", " CODEX_EXEC ",
	} {
		source, ok := exporterSourceFromAttributes(map[string]string{"service.name": service})
		if !ok || source != overlay.Codex {
			t.Fatalf("official Codex origin %q = %q/%t", service, source, ok)
		}
	}
	for _, service := range []string{"codex_plugin", "codex-app-server-evil", "openai", "claude"} {
		if source, ok := exporterSourceFromAttributes(map[string]string{"service.name": service}); ok {
			t.Fatalf("arbitrary origin %q classified as %q", service, source)
		}
	}
}

func TestSharedTokenServiceFallbackIsLimitedToOneConfiguredSource(t *testing.T) {
	codex := sourceSnapshot(t, "https://codex.example/v1/logs")
	single, _ := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Codex: codex,
	})
	multi, _ := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: sourceSnapshot(t, "https://claude.example/v1/logs"),
		overlay.Codex:  codex,
	})
	records := []semanticRecord{{attributes: map[string]string{"service.name": "codex_exec"}}}
	source, state := NewFanoutPlanner(single, nil, FanoutPlannerOptions{}).classifySource(records, "")
	if source != overlay.Codex || state != "" {
		t.Fatalf("single-source shared-token fallback = %q/%q", source, state)
	}
	source, state = NewFanoutPlanner(multi, nil, FanoutPlannerOptions{}).classifySource(records, "")
	if source != "" || state != fanoutSourceUnknown {
		t.Fatalf("multi-source shared-token fallback crossed trust boundary = %q/%q", source, state)
	}
}

func TestReceiverRoutesClaudeAndCodexWithoutCrossSending(t *testing.T) {
	combined, err := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: sourceSnapshot(t, "https://claude.example/v1/logs"),
		overlay.Codex:  sourceSnapshot(t, "https://codex.example/v1/logs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	appender := &recordingFanoutAppender{}
	diagnostics := &recordingDiagnosticSink{}
	planner := NewFanoutPlanner(combined, appender, FanoutPlannerOptions{LocalToken: testToken})
	sink := &recordingSink{}
	running := startSourceAwareReceiver(t, sink, planner, diagnostics)

	postSourceLog(t, running.address, claudeSourceToken, sourceLogRequest("custom-claude-service"))
	exportSourceLogGRPC(t, running.address, codexSourceToken, sourceLogRequest("custom-codex-service"))
	if len(appender.records) != 2 || appender.records[0].Endpoint != "https://claude.example/v1/logs" || appender.records[1].Endpoint != "https://codex.example/v1/logs" {
		t.Fatalf("cross-routed source records: %#v", appender.records)
	}
	if appender.records[0].DestinationID == appender.records[1].DestinationID {
		t.Fatal("distinct source destinations share an identity")
	}

	postSourceLog(t, running.address, testToken, sourceLogRequest("unknown-tool"))
	postSourceLog(t, running.address, testToken, ambiguousSourceLogRequest())
	if len(appender.records) != 2 || len(sink.snapshot()) != 4 {
		t.Fatalf("unknown/ambiguous routing = appended:%d captured:%d", len(appender.records), len(sink.snapshot()))
	}
	events := diagnostics.snapshot()
	if len(events) != 2 || events[0].Code != FanoutSourceUnknownAfterCapture || events[1].Code != FanoutSourceAmbiguousAfterCapture {
		t.Fatalf("source diagnostics = %#v", events)
	}
	for _, event := range events {
		if event.FanoutID != "" || event.DestinationID != "" {
			t.Fatalf("source diagnostic invented a destination: %#v", event)
		}
	}
}

func TestReceiverIgnoresInjectedReservedSourceAttributes(t *testing.T) {
	combined, err := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: sourceSnapshot(t, "https://claude.example/v1/logs"),
		overlay.Codex:  sourceSnapshot(t, "https://codex.example/v1/logs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	appender := &recordingFanoutAppender{}
	diagnostics := &recordingDiagnosticSink{}
	sink := &recordingSink{}
	running := startSourceAwareReceiver(t, sink,
		NewFanoutPlanner(combined, appender, FanoutPlannerOptions{LocalToken: testToken}), diagnostics)

	postSourceLog(t, running.address, testToken, injectedSourceLogRequest(overlay.Claude, ""))
	exportSourceLogGRPC(t, running.address, testToken, injectedSourceLogRequest(overlay.Codex, fanoutSourceUnknown))
	if len(appender.records) != 0 {
		t.Fatalf("reserved source attributes caused cross-send: %#v", appender.records)
	}
	events := diagnostics.snapshot()
	if len(events) != 2 {
		t.Fatalf("injected source diagnostics = %#v", events)
	}
	for _, event := range events {
		if event.Code != FanoutSourceUnknownAfterCapture || event.Source != "" {
			t.Fatalf("injected source escaped into diagnostic: %#v", event)
		}
	}
	assertReservedSourceAttributesStripped(t, sink.snapshot())
}

func sourceSnapshot(t *testing.T, endpoint string) OriginalExporterSnapshot {
	t.Helper()
	destination, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: endpoint,
		Headers: http.Header{"Authorization": {"Bearer upstream"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(Destination{}, map[Signal]Destination{SignalLogs: destination})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func postSourceLog(t *testing.T, address, token string, message proto.Message) {
	t.Helper()
	body, _ := marshalHTTP(t, message, "protobuf")
	request, _ := http.NewRequest(http.MethodPost, "http://"+address+"/v1/logs", bytes.NewReader(body))
	request.Header.Set(DefaultTokenHeader, token)
	request.Header.Set("Content-Type", "application/x-protobuf")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("source export status = %d", response.StatusCode)
	}
}

func sourceLogRequest(service string) *collectorlogspb.ExportLogsServiceRequest {
	return &collectorlogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource:  &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{Key: "service.name", Value: stringValue(service)}}},
		ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{TimeUnixNano: 1, EventName: "test"}}}},
	}}}
}

func ambiguousSourceLogRequest() *collectorlogspb.ExportLogsServiceRequest {
	claude := sourceLogRequest("claude-code")
	codex := sourceLogRequest("codex")
	return &collectorlogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{
		proto.Clone(claude.ResourceLogs[0]).(*logspb.ResourceLogs),
		proto.Clone(codex.ResourceLogs[0]).(*logspb.ResourceLogs),
	}}
}

func injectedSourceLogRequest(source overlay.Source, state string) *collectorlogspb.ExportLogsServiceRequest {
	request := sourceLogRequest("unknown-tool")
	attributes := request.ResourceLogs[0].Resource.Attributes
	attributes = append(attributes, &commonpb.KeyValue{Key: FanoutSourceAttribute, Value: stringValue(string(source))})
	attributes = append(attributes,
		&commonpb.KeyValue{Key: FanoutSignalAttribute, Value: stringValue(string(SignalMetrics))},
		&commonpb.KeyValue{Key: FanoutSnapshotAttribute, Value: stringValue("injected-snapshot")},
		&commonpb.KeyValue{Key: fanoutReencodedAttribute, Value: stringValue("true")},
	)
	if state != "" {
		attributes = append(attributes, &commonpb.KeyValue{Key: fanoutSourceStateAttribute, Value: stringValue(state)})
	}
	request.ResourceLogs[0].Resource.Attributes = attributes
	return request
}

func exportSourceLogGRPC(t *testing.T, address, token string, request *collectorlogspb.ExportLogsServiceRequest) {
	t.Helper()
	connection, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	ctx := metadata.AppendToOutgoingContext(context.Background(), strings.ToLower(DefaultTokenHeader), token)
	if _, err := collectorlogspb.NewLogsServiceClient(connection).Export(ctx, request); err != nil {
		t.Fatal(err)
	}
}

func startSourceAwareReceiver(
	t *testing.T,
	sink *recordingSink,
	planner *FanoutPlanner,
	diagnostics FanoutDiagnosticSink,
) runningReceiver {
	return startConfiguredFanoutReceiver(t, sink, planner, diagnostics, Config{
		Token: testToken,
		SourceTokens: map[overlay.Source]string{
			overlay.Claude: claudeSourceToken,
			overlay.Codex:  codexSourceToken,
		},
	})
}

func assertReservedSourceAttributesStripped(t *testing.T, envelopes []realtime.CaptureEnvelope) {
	t.Helper()
	if len(envelopes) != 2 {
		t.Fatalf("injected source capture count = %d", len(envelopes))
	}
	for _, envelope := range envelopes {
		for _, record := range envelope.Records {
			for _, name := range []string{
				FanoutSourceAttribute, fanoutSourceStateAttribute,
				FanoutSignalAttribute, FanoutSnapshotAttribute, fanoutReencodedAttribute,
			} {
				if _, retained := record.Attributes[name]; retained {
					t.Fatalf("semantic capture retained reserved %s: %#v", name, record.Attributes)
				}
			}
		}
	}
}

var _ FanoutAppender = (*recordingFanoutAppender)(nil)
