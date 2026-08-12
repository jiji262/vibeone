package otel

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestPlannerTranscodesHTTPProtobufThroughSpoolToGRPC(t *testing.T) {
	address, captured := startGRPCCaptureServer(t)
	destination := mustDestination(t, DestinationConfig{
		Protocol: "grpc", Endpoint: "https://" + address,
		GRPCMethod: SignalLogs.grpcMethod(), GRPCCompressor: "gzip",
		TLS:      realtime.TLSSnapshot{InsecureSkipVerify: true},
		Metadata: map[string][]string{"authorization": {"Bearer upstream"}},
	})
	planner, spool := plannerWithDestination(t, SignalLogs, destination)
	message := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	record, err := planner.AppendHTTP(context.Background(), SignalLogs, realtime.CaptureEnvelope{
		EnvelopeID: "http-to-grpc", Payload: body, ContentType: "application/x-protobuf",
	}, message)
	if err != nil {
		t.Fatal(err)
	}
	if record.GRPCCompressor != "gzip" {
		t.Fatalf("transcoded gRPC compressor = %q", record.GRPCCompressor)
	}
	if err := NewFanout(FanoutOptions{}).Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	assertGRPCPlannerDelivery(t, <-captured, message, spool, record.FanoutID)
}

func TestPlannerTranscodesGRPCThroughSpoolToHTTPJSONGzip(t *testing.T) {
	captured := make(chan httpCapture, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		captured <- captureHTTPRequest(t, request)
	}))
	defer server.Close()
	destination := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: server.URL, ContentType: "application/json", ContentEncoding: "gzip",
		Headers: http.Header{"Content-Type": {"text/plain"}},
	})
	planner, spool := plannerWithDestination(t, SignalLogs, destination)
	message := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	record, err := planner.AppendGRPC(context.Background(), SignalLogs,
		realtime.CaptureEnvelope{EnvelopeID: "grpc-to-http-json"}, message)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewFanout(FanoutOptions{}).Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	got := <-captured
	assertHTTPJSONCapture(t, got, message)
	if _, pending := spool.lookup(record.FanoutID); pending {
		t.Fatal("transcoded HTTP record remains pending")
	}
}

func TestSourceAwarePlannerTranscodesClaudeSignalsAndCodexLogs(t *testing.T) {
	claude := snapshotFromConfigs(t, map[Signal]DestinationConfig{
		SignalLogs:    {Protocol: "grpc", Endpoint: "https://claude.example:4317"},
		SignalTraces:  {Protocol: "http", Endpoint: "https://claude.example/v1/traces", ContentType: "application/json"},
		SignalMetrics: {Protocol: "http", Endpoint: "https://claude.example/v1/metrics", ContentType: "application/x-protobuf"},
	})
	codex := snapshotFromConfigs(t, map[Signal]DestinationConfig{
		SignalLogs: {Protocol: "http", Endpoint: "https://codex.example/v1/logs", ContentType: "application/json"},
	})
	combined, err := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: claude, overlay.Codex: codex,
	})
	if err != nil {
		t.Fatal(err)
	}
	appender := &recordingFanoutAppender{}
	planner := NewFanoutPlanner(combined, appender, FanoutPlannerOptions{})
	fixtures := []transcodeFixture{
		{overlay.Claude, SignalLogs, logRequest(), "grpc", "application/x-protobuf"},
		{overlay.Claude, SignalTraces, traceRequest(), "http", "application/json"},
		{overlay.Claude, SignalMetrics, metricRequest(), "http", "application/x-protobuf"},
		{overlay.Codex, SignalLogs, logRequest(), "http", "application/json"},
	}
	for index, fixture := range fixtures {
		envelope := verifiedSourceEnvelope(fixture.source, index)
		if _, err := planner.AppendGRPC(context.Background(), fixture.signal, envelope, fixture.message); err != nil {
			t.Fatalf("%s/%s transcode: %v", fixture.source, fixture.signal, err)
		}
	}
	assertTranscodeRecords(t, appender.records, fixtures)
}

type transcodeFixture struct {
	source      overlay.Source
	signal      Signal
	message     proto.Message
	protocol    string
	contentType string
}

type httpCapture struct {
	header http.Header
	body   []byte
	err    error
}

func captureHTTPRequest(t *testing.T, request *http.Request) httpCapture {
	t.Helper()
	reader, err := gzip.NewReader(request.Body)
	if err != nil {
		return httpCapture{err: err}
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	return httpCapture{header: request.Header.Clone(), body: body, err: err}
}

func assertHTTPJSONCapture(t *testing.T, got httpCapture, want proto.Message) {
	t.Helper()
	if got.err != nil {
		t.Fatal(got.err)
	}
	decoded := &collectorlogspb.ExportLogsServiceRequest{}
	if err := protojson.Unmarshal(got.body, decoded); err != nil || !proto.Equal(decoded, want) {
		t.Fatalf("transcoded HTTP JSON = %q, err=%v", got.body, err)
	}
	if got.header.Get("Content-Type") != "application/json" || got.header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("transcoded HTTP headers = %#v", got.header)
	}
}

func plannerWithDestination(t *testing.T, signal Signal, destination Destination) (*FanoutPlanner, *memorySpool) {
	t.Helper()
	snapshot := snapshotWithDestination(t, signal, destination)
	spool := newMemorySpool()
	return NewFanoutPlanner(snapshot, spool, FanoutPlannerOptions{}), spool
}

func snapshotWithDestination(t *testing.T, signal Signal, destination Destination) OriginalExporterSnapshot {
	t.Helper()
	snapshot, err := NewOriginalExporterSnapshot(Destination{}, map[Signal]Destination{signal: destination})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func mustDestination(t *testing.T, config DestinationConfig) Destination {
	t.Helper()
	destination, err := NewDestination(config)
	if err != nil {
		t.Fatal(err)
	}
	return destination
}

func snapshotFromConfigs(t *testing.T, configs map[Signal]DestinationConfig) OriginalExporterSnapshot {
	t.Helper()
	destinations := make(map[Signal]Destination, len(configs))
	for signal, config := range configs {
		config.GRPCMethod = firstNonEmpty(config.GRPCMethod, signal.grpcMethod())
		destinations[signal] = mustDestination(t, config)
	}
	snapshot, err := NewOriginalExporterSnapshot(Destination{}, destinations)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func verifiedSourceEnvelope(source overlay.Source, index int) realtime.CaptureEnvelope {
	return realtime.CaptureEnvelope{
		EnvelopeID: string(source) + "-transcode-" + string(rune('0'+index)),
		Attributes: map[string]string{
			FanoutSourceAttribute: string(source), fanoutSourceStateAttribute: fanoutSourceKnown,
		},
	}
}

func assertTranscodeRecords(t *testing.T, records []realtime.FanoutRecord, fixtures []transcodeFixture) {
	t.Helper()
	if len(records) != len(fixtures) {
		t.Fatalf("transcode records = %d, want %d", len(records), len(fixtures))
	}
	for index, record := range records {
		fixture := fixtures[index]
		if record.Protocol != fixture.protocol || record.ContentType != fixture.contentType {
			t.Fatalf("record %d transport = %q/%q", index, record.Protocol, record.ContentType)
		}
		assertEncodedMessage(t, record, fixture.message)
	}
	if records[0].DestinationID == records[3].DestinationID {
		t.Fatal("Claude/Codex logs transcode destinations share identity")
	}
}

func assertEncodedMessage(t *testing.T, record realtime.FanoutRecord, want proto.Message) {
	t.Helper()
	got := proto.Clone(want)
	proto.Reset(got)
	var err error
	if record.ContentType == "application/json" {
		err = protojson.Unmarshal(record.Body, got)
	} else {
		err = proto.Unmarshal(record.Body, got)
	}
	if err != nil || !proto.Equal(got, want) {
		t.Fatalf("encoded %s message mismatch: err=%v body=%q", record.Signal, err, bytes.TrimSpace(record.Body))
	}
}
