package otel

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

const testToken = "test-otel-token"

func TestReceiverDefaultsMatchLocalOverlay(t *testing.T) {
	if DefaultAddress != "127.0.0.1:18082" || DefaultTokenHeader != "X-VibeOne-Usage-Token" {
		t.Fatalf("receiver defaults = %q / %q", DefaultAddress, DefaultTokenHeader)
	}
	// receiver 认的头名必须与 overlay 写进用户配置的头名逐字一致。
	if DefaultTokenHeader != overlay.UsageTokenHeader {
		t.Fatalf("receiver header %q != overlay header %q", DefaultTokenHeader, overlay.UsageTokenHeader)
	}
	if MaxHTTPWireBytes != 16<<20 || MaxHTTPDecodedBytes != 64<<20 || GRPCMaxRecvMsgSize != 16<<20 {
		t.Fatalf("receiver limits = %d / %d / %d", MaxHTTPWireBytes, MaxHTTPDecodedBytes, GRPCMaxRecvMsgSize)
	}
}

type recordingSink struct {
	mu        sync.Mutex
	envelopes []realtime.CaptureEnvelope
	err       error
	entered   chan struct{}
	release   <-chan struct{}
}

func (sink *recordingSink) SubmitDurable(ctx context.Context, envelope realtime.CaptureEnvelope) error {
	if sink.entered != nil {
		select {
		case sink.entered <- struct{}{}:
		default:
		}
	}
	if sink.release != nil {
		select {
		case <-sink.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if sink.err != nil {
		return sink.err
	}
	sink.mu.Lock()
	sink.envelopes = append(sink.envelopes, envelope)
	sink.mu.Unlock()
	return nil
}

func (sink *recordingSink) snapshot() []realtime.CaptureEnvelope {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return append([]realtime.CaptureEnvelope(nil), sink.envelopes...)
}

type testSequencer struct {
	mu       sync.Mutex
	sequence uint64
}

func (*testSequencer) ProducerID() string { return "otel-producer" }

func (sequencer *testSequencer) NextSequence() uint64 {
	sequencer.mu.Lock()
	defer sequencer.mu.Unlock()
	sequencer.sequence++
	return sequencer.sequence
}

type runningReceiver struct {
	receiver *Receiver
	address  string
	sink     *recordingSink
}

func startReceiver(t *testing.T, sink *recordingSink) runningReceiver {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := NewReceiver(Config{
		Token:     testToken,
		Sequencer: &testSequencer{},
	}, sink)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- receiver.Serve(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := receiver.Shutdown(ctx); err != nil {
			t.Errorf("shutdown receiver: %v", err)
		}
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Errorf("serve receiver: %v", err)
			}
		case <-ctx.Done():
			t.Error("receiver did not stop")
		}
	})
	return runningReceiver{receiver: receiver, address: listener.Addr().String(), sink: sink}
}

type signalFixture struct {
	name string
	path string
	kind string
	new  func() proto.Message
}

func signalFixtures() []signalFixture {
	return []signalFixture{
		{name: "logs", path: "/v1/logs", kind: "otel_log", new: logRequest},
		{name: "traces", path: "/v1/traces", kind: "otel_span", new: traceRequest},
		{name: "metrics", path: "/v1/metrics", kind: "otel_metric", new: metricRequest},
	}
}

func logRequest() proto.Message {
	return &collectorlogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: testResource(), ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{
			TimeUnixNano: 10, EventName: "gen_ai.usage", TraceId: bytesOf(16, 1), SpanId: bytesOf(8, 2),
			Body: stringValue("done"), Attributes: testAttributes(),
		}}}},
	}}}
}

func traceRequest() proto.Message {
	return &collectortracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource: testResource(), ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{{
			TraceId: bytesOf(16, 3), SpanId: bytesOf(8, 4), Name: "chat", StartTimeUnixNano: 20,
			EndTimeUnixNano: 30, Attributes: testAttributes(),
		}}}},
	}}}
}

func metricRequest() proto.Message {
	return &collectormetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: testResource(), ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{
			Name: "gen_ai.client.token.usage", Unit: "{token}", Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{
				DataPoints: []*metricspb.NumberDataPoint{{TimeUnixNano: 40, Attributes: testAttributes(), Value: &metricspb.NumberDataPoint_AsInt{AsInt: 12}}},
			}},
		}}}},
	}}}
}

func testResource() *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{Key: "service.name", Value: stringValue("codex")}}}
}

func testAttributes() []*commonpb.KeyValue {
	return []*commonpb.KeyValue{
		{Key: "session.id", Value: stringValue("session-1")},
		{Key: "request.id", Value: stringValue("request-1")},
	}
}

func stringValue(value string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}
}

func bytesOf(size int, value byte) []byte {
	result := make([]byte, size)
	for index := range result {
		result[index] = value
	}
	return result
}

func TestLocalTokenUses32RandomBytesAndRawBase64URL(t *testing.T) {
	first, err := GenerateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 32 || first == second {
		t.Fatalf("token entropy = %d bytes, duplicate = %v", len(decoded), first == second)
	}
}
