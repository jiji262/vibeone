package otel

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestEnsureEnvelopeRecoversHTTPJSONGzipToGRPCIdempotently(t *testing.T) {
	destination := mustDestination(t, DestinationConfig{
		Protocol: "grpc", Endpoint: "https://collector.example:4317",
		GRPCMethod: SignalLogs.grpcMethod(), GRPCCompressor: "gzip",
	})
	planner, spool := plannerWithDestination(t, SignalLogs, destination)
	message := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	jsonBody, err := protojson.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	body, err := encodeHTTPFanout(jsonBody, "gzip")
	if err != nil {
		t.Fatal(err)
	}
	envelope := realtime.CaptureEnvelope{
		EnvelopeID: "capture-only-http", ProducerID: "receiver", Sequence: 1,
		Kind: "otel_log", Payload: body,
		ContentType: "application/json", ContentEncoding: "gzip",
		Attributes: map[string]string{FanoutSnapshotAttribute: planner.SnapshotID()},
	}
	first, err := planner.EnsureEnvelope(context.Background(), envelope)
	if err != nil {
		t.Fatal(err)
	}
	second, err := planner.EnsureEnvelope(context.Background(), envelope)
	if err != nil {
		t.Fatal(err)
	}
	if first.FanoutID != second.FanoutID || !bytes.Equal(first.Body, second.Body) ||
		len(spool.records) != 1 || first.GRPCCompressor != "gzip" {
		t.Fatalf("recovery idempotency/compressor = %#v / %#v pending=%d", first, second, len(spool.records))
	}
	decoded := &collectorlogspb.ExportLogsServiceRequest{}
	if err := proto.Unmarshal(first.Body, decoded); err != nil || !proto.Equal(decoded, message) {
		t.Fatalf("recovered gRPC proto = %#v, err=%v", decoded, err)
	}
}

func TestEnsureEnvelopeRecoversDeterministicGRPCToHTTPJSONGzip(t *testing.T) {
	destination := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs",
		ContentType: "application/json", ContentEncoding: "gzip",
	})
	planner, _ := plannerWithDestination(t, SignalLogs, destination)
	message := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	record, err := planner.EnsureEnvelope(context.Background(), realtime.CaptureEnvelope{
		EnvelopeID: "capture-only-grpc", ProducerID: "receiver", Sequence: 2,
		Kind: "otel_log", Payload: body,
		ContentType: "application/x-protobuf", Attributes: map[string]string{
			fanoutReencodedAttribute: "true", FanoutSnapshotAttribute: planner.SnapshotID(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	decodedBody, err := decodeGzip(record.Body)
	if err != nil {
		t.Fatal(err)
	}
	decoded := &collectorlogspb.ExportLogsServiceRequest{}
	if err := protojson.Unmarshal(decodedBody, decoded); err != nil || !proto.Equal(decoded, message) {
		t.Fatalf("recovered HTTP JSON = %q, err=%v", decodedBody, err)
	}
	if record.ContentType != "application/json" || record.ContentEncoding != "gzip" {
		t.Fatalf("recovered HTTP encoding = %q/%q", record.ContentType, record.ContentEncoding)
	}
}

func TestFanoutIdentityIncludesCaptureProducerAndSequence(t *testing.T) {
	destination := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs",
	})
	planner, spool := plannerWithDestination(t, SignalLogs, destination)
	envelopes := []realtime.CaptureEnvelope{
		{EnvelopeID: "shared", ProducerID: "producer-a", Sequence: 1, Payload: []byte("body")},
		{EnvelopeID: "shared", ProducerID: "producer-b", Sequence: 1, Payload: []byte("body")},
		{EnvelopeID: "shared", ProducerID: "producer-a", Sequence: 2, Payload: []byte("body")},
	}
	ids := make(map[string]struct{}, len(envelopes))
	for _, envelope := range envelopes {
		record, err := planner.AppendHTTP(context.Background(), SignalLogs, envelope)
		if err != nil {
			t.Fatal(err)
		}
		ids[record.FanoutID] = struct{}{}
	}
	if len(ids) != len(envelopes) || len(spool.records) != len(envelopes) {
		t.Fatalf("capture identities collided: ids=%#v records=%d", ids, len(spool.records))
	}
}

func TestFanoutIdentitySurvivesDestinationConfigChangeAndKeepsFirstRecord(t *testing.T) {
	firstDestination := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://first.example/v1/logs",
	})
	secondDestination := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://second.example/v1/logs",
	})
	firstSnapshot := snapshotWithDestination(t, SignalLogs, firstDestination)
	secondSnapshot := snapshotWithDestination(t, SignalLogs, secondDestination)
	spool := newMemorySpool()
	firstPlanner := NewFanoutPlanner(firstSnapshot, spool, FanoutPlannerOptions{})
	secondPlanner := NewFanoutPlanner(secondSnapshot, spool, FanoutPlannerOptions{})
	envelope := realtime.CaptureEnvelope{
		ProducerID: "producer", Sequence: 7, EnvelopeID: "stable", Payload: []byte("body"),
	}
	first, err := firstPlanner.AppendHTTP(context.Background(), SignalLogs, envelope)
	if err != nil {
		t.Fatal(err)
	}
	second, err := secondPlanner.AppendHTTP(context.Background(), SignalLogs, envelope)
	if err != nil {
		t.Fatal(err)
	}
	kept, ok := spool.lookup(first.FanoutID)
	if first.FanoutID != second.FanoutID || !strings.HasPrefix(first.FanoutID, "fanout-v1-") ||
		first.DestinationID == second.DestinationID ||
		!ok || len(spool.records) != 1 || kept.Endpoint != first.Endpoint {
		t.Fatalf("config-change identity/first-writer = first:%#v second:%#v kept:%#v", first, second, kept)
	}
}

func TestEnsureEnvelopeFailsClosedAcrossCaptureOnlySnapshotChange(t *testing.T) {
	first := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://first.example/v1/logs",
	})
	second := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://second.example/v1/logs",
	})
	sink := &recordingSink{}
	firstSnapshotID, err := NewExporterSnapshotID()
	if err != nil {
		t.Fatal(err)
	}
	secondSnapshotID, err := NewExporterSnapshotID()
	if err != nil {
		t.Fatal(err)
	}
	capturePlanner := NewFanoutPlanner(snapshotWithDestination(t, SignalLogs, first),
		&orderedFailingAppender{sink: sink, err: errors.New("outbox unavailable")},
		FanoutPlannerOptions{SnapshotID: firstSnapshotID})
	running := startFanoutReceiver(t, sink, capturePlanner, &recordingDiagnosticSink{})
	postSourceLog(t, running.address, testToken, sourceLogRequest("custom-service"))
	envelope := sink.snapshot()[0]
	if envelope.Attributes[FanoutSnapshotAttribute] != capturePlanner.SnapshotID() {
		t.Fatalf("capture snapshot binding = %#v", envelope.Attributes)
	}

	changedSpool := newMemorySpool()
	changed := NewFanoutPlanner(snapshotWithDestination(t, SignalLogs, second), changedSpool,
		FanoutPlannerOptions{SnapshotID: secondSnapshotID})
	if _, err := changed.EnsureEnvelope(context.Background(), envelope); !errors.Is(err, ErrFanoutSnapshotUnavailable) ||
		ClassifyFanoutEnsureError(err) != FanoutEnsureRetryable || len(changedSpool.records) != 0 {
		t.Fatalf("changed snapshot recovery = err:%v pending:%d", err, len(changedSpool.records))
	}
	recoverySpool := newMemorySpool()
	recovery := NewFanoutPlanner(snapshotWithDestination(t, SignalLogs, first), recoverySpool,
		FanoutPlannerOptions{SnapshotID: firstSnapshotID})
	if _, err := recovery.EnsureEnvelope(context.Background(), envelope); err != nil || len(recoverySpool.records) != 1 {
		t.Fatalf("capture-time snapshot recovery = err:%v pending:%d", err, len(recoverySpool.records))
	}
}

func TestClassifyFanoutEnsureErrorForReplayAckGate(t *testing.T) {
	for _, fixture := range []struct {
		err  error
		want FanoutEnsureDisposition
	}{
		{nil, FanoutEnsureSucceeded},
		{ErrFanoutSourceUnknown, FanoutEnsureTerminal},
		{ErrFanoutSourceAmbiguous, FanoutEnsureTerminal},
		{ErrFanoutCaptureInvalid, FanoutEnsureTerminal},
		{ErrFanoutSnapshotUnavailable, FanoutEnsureRetryable},
		{ErrFanoutEnqueue, FanoutEnsureRetryable},
		{context.Canceled, FanoutEnsureRetryable},
	} {
		if got := ClassifyFanoutEnsureError(fixture.err); got != fixture.want {
			t.Fatalf("classify %v = %q, want %q", fixture.err, got, fixture.want)
		}
	}
}

func decodeGzip(body []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}
