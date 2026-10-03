package otel

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"
)

func TestOriginalExporterSnapshotUsesSignalPrecedenceAndOwnsInputs(t *testing.T) {
	caBundle := []byte("base-ca")
	baseHeaders := http.Header{"Authorization": {"Bearer base"}}
	base, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: "https://base.example/v1/logs",
		Headers: baseHeaders, TLS: realtime.TLSSnapshot{ServerName: "base.example", CABundle: caBundle},
	})
	if err != nil {
		t.Fatal(err)
	}
	logMetadata := map[string][]string{"authorization": {"Bearer logs"}}
	logs, err := NewDestination(DestinationConfig{
		Protocol: "grpc", Endpoint: "https://logs.example:4317",
		GRPCMethod: SignalLogs.grpcMethod(), GRPCCompressor: "gzip", Metadata: logMetadata,
		TLS: realtime.TLSSnapshot{ServerName: "logs.example", ClientCert: []byte("cert"), ClientKey: []byte("key")},
	})
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := NewDestination(DestinationConfig{Endpoint: "https://metrics.example/v1/metrics"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(base, map[Signal]Destination{SignalLogs: logs, SignalMetrics: metrics})
	if err != nil {
		t.Fatal(err)
	}
	baseHeaders.Set("Authorization", "Bearer mutated")
	caBundle[0] = 'X'
	logMetadata["authorization"][0] = "Bearer mutated"

	gotLogs, ok := snapshot.Destination(SignalLogs)
	if !ok || gotLogs.Protocol() != "grpc" || gotLogs.Endpoint() != "https://logs.example:4317" {
		t.Fatalf("logs destination = %#v, ok=%t", gotLogs, ok)
	}
	if gotLogs.Metadata().Get("authorization")[0] != "Bearer logs" || gotLogs.GRPCCompressor() != "gzip" {
		t.Fatalf("logs metadata/compressor = %#v / %q", gotLogs.Metadata(), gotLogs.GRPCCompressor())
	}
	assertSnapshotPrecedenceAndOwnership(t, snapshot)
}

func assertSnapshotPrecedenceAndOwnership(t *testing.T, snapshot OriginalExporterSnapshot) {
	t.Helper()
	gotTraces, ok := snapshot.Destination(SignalTraces)
	if !ok || gotTraces.Endpoint() != "https://base.example/v1/logs" {
		t.Fatalf("trace fallback = %#v, ok=%t", gotTraces, ok)
	}
	if gotTraces.Headers().Get("Authorization") != "Bearer base" || string(gotTraces.TLS().CABundle) != "base-ca" {
		t.Fatalf("snapshot aliased caller inputs: headers=%#v tls=%#v", gotTraces.Headers(), gotTraces.TLS())
	}
	gotMetrics, ok := snapshot.Destination(SignalMetrics)
	if !ok || gotMetrics.Protocol() != "http" || gotMetrics.Endpoint() != "https://metrics.example/v1/metrics" || gotMetrics.Headers().Get("Authorization") != "Bearer base" {
		t.Fatalf("per-signal field precedence = %#v, ok=%t", gotMetrics, ok)
	}
	copyHeaders := gotTraces.Headers()
	copyHeaders.Set("Authorization", "Bearer caller-change")
	if snapshotHeaders := gotTraces.Headers(); snapshotHeaders.Get("Authorization") != "Bearer base" {
		t.Fatalf("destination getter exposed mutable headers: %#v", snapshotHeaders)
	}
}

func TestFanoutPlannerHTTPPreservesExactEntityAndStableSafeIdentity(t *testing.T) {
	destination, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs",
		Headers: http.Header{
			"Authorization":          {"Bearer upstream-secret"},
			DefaultTokenHeader:       {"local-secret"},
			FanoutHopHeader:          {"9"},
			"X-Original-Exporter-ID": {"primary"},
		},
		TLS: realtime.TLSSnapshot{ServerName: "collector.example", CABundle: []byte("ca")},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	appender := &recordingFanoutAppender{}
	planner := NewFanoutPlanner(snapshot, appender, FanoutPlannerOptions{
		LocalToken: "local-secret", LocalTokenHeaders: []string{DefaultTokenHeader},
	})
	entity := []byte{0x1f, 0x8b, 0x08, 0x00, 0xaa, 0xbb}
	envelope := realtime.CaptureEnvelope{
		EnvelopeID: "envelope-http", Payload: entity,
		ContentType: "application/x-protobuf", ContentEncoding: "gzip",
	}
	first, err := planner.AppendHTTP(context.Background(), SignalLogs, envelope)
	if err != nil {
		t.Fatal(err)
	}
	second, err := planner.AppendHTTP(context.Background(), SignalLogs, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if first.FanoutID == "" || first.DestinationID == "" || first.FanoutID != second.FanoutID || first.DestinationID != second.DestinationID {
		t.Fatalf("unstable identities: first=%#v second=%#v", first, second)
	}
	if !bytes.Equal(first.Body, entity) || first.ContentEncoding != "gzip" || first.ContentType != "application/x-protobuf" {
		t.Fatalf("HTTP entity changed: %#v", first)
	}
	if first.Headers.Get("Authorization") != "Bearer upstream-secret" || first.Headers.Get(DefaultTokenHeader) != "" || first.Headers.Get(FanoutHopHeader) != "1" {
		t.Fatalf("unsafe fanout headers: %#v", first.Headers)
	}
	if first.TLS.ServerName != "collector.example" || string(first.TLS.CABundle) != "ca" || len(appender.records) != 2 {
		t.Fatalf("TLS/append mismatch: tls=%#v records=%d", first.TLS, len(appender.records))
	}
}

func TestFanoutPlannerGRPCUsesDeterministicProtoAndSnapshotTransport(t *testing.T) {
	destination, err := NewDestination(DestinationConfig{
		Protocol: "grpc", Endpoint: "https://collector.example:4317",
		GRPCMethod: SignalLogs.grpcMethod(), GRPCCompressor: "gzip",
		Metadata: map[string][]string{
			"authorization":    {"Bearer upstream-secret"},
			DefaultTokenHeader: {"local-secret"},
		},
		TLS: realtime.TLSSnapshot{ServerName: "collector.example", InsecureSkipVerify: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(Destination{}, map[Signal]Destination{SignalLogs: destination})
	if err != nil {
		t.Fatal(err)
	}
	appender := &recordingFanoutAppender{}
	planner := NewFanoutPlanner(snapshot, appender, FanoutPlannerOptions{LocalToken: "local-secret"})
	message := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	record, err := planner.AppendGRPC(context.Background(), SignalLogs,
		realtime.CaptureEnvelope{EnvelopeID: "envelope-grpc"}, message)
	if err != nil {
		t.Fatal(err)
	}
	decoded := &collectorlogspb.ExportLogsServiceRequest{}
	if err := proto.Unmarshal(record.Body, decoded); err != nil || !proto.Equal(decoded, message) {
		t.Fatalf("gRPC deterministic body is not proto-equal: err=%v equal=%t", err, proto.Equal(decoded, message))
	}
	wantBody, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil || !bytes.Equal(record.Body, wantBody) {
		t.Fatalf("gRPC body is not deterministic: err=%v", err)
	}
	if record.GRPCMethod != SignalLogs.grpcMethod() || record.GRPCCompressor != "gzip" || record.Metadata["authorization"][0] != "Bearer upstream-secret" {
		t.Fatalf("gRPC transport changed: %#v", record)
	}
	if len(record.Metadata[strings.ToLower(DefaultTokenHeader)]) != 0 || record.Metadata[strings.ToLower(FanoutHopHeader)][0] != "1" {
		t.Fatalf("unsafe gRPC metadata: %#v", record.Metadata)
	}
}

func TestFanoutPlannerSuppressesConfiguredLocalDestination(t *testing.T) {
	destination, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: "http://localhost:18082/v1/logs",
		Headers: http.Header{DefaultTokenHeader: {"local-secret"}, FanoutHopHeader: {"9"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	appender := &recordingFanoutAppender{}
	planner := NewFanoutPlanner(snapshot, appender, FanoutPlannerOptions{
		LocalToken: "local-secret", LocalEndpoints: []string{"http://127.0.0.1:18082"},
	})
	message := logRequest()
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	envelopes := []func() (realtime.FanoutRecord, error){
		func() (realtime.FanoutRecord, error) {
			return planner.AppendHTTP(context.Background(), SignalLogs,
				realtime.CaptureEnvelope{EnvelopeID: "local-http", Payload: body})
		},
		func() (realtime.FanoutRecord, error) {
			return planner.AppendGRPC(context.Background(), SignalLogs,
				realtime.CaptureEnvelope{EnvelopeID: "local-grpc"}, message)
		},
		func() (realtime.FanoutRecord, error) {
			return planner.EnsureEnvelope(context.Background(), realtime.CaptureEnvelope{
				EnvelopeID: "local-replay", Kind: "otel_log", Payload: body,
				ContentType: "application/x-protobuf",
				Attributes:  map[string]string{FanoutSnapshotAttribute: planner.SnapshotID()},
			})
		},
	}
	for _, suppress := range envelopes {
		record, err := suppress()
		if err != nil || record.FanoutID != "" || len(appender.records) != 0 {
			t.Fatalf("local destination was enqueued: record=%#v err=%v pending=%d", record, err, len(appender.records))
		}
	}
}

type recordingFanoutAppender struct {
	records []realtime.FanoutRecord
	err     error
}

func (appender *recordingFanoutAppender) Append(_ context.Context, record realtime.FanoutRecord) error {
	appender.records = append(appender.records, record)
	return appender.err
}
